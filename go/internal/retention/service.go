// Package retention is the physical clean-up of what has expired: the text past the retention of its project and the
// ledger past the retention of its environment. Both are hidden at read time first (see the floor of db.Environment
// and the text rule in ARCHITECTURE.md), so a sweep that runs late, or never, only delays the removal of data nobody
// can read.
package retention

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/timekey"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Job names; both sweeps run at most once an hour, started by activity.
const (
	TextSweepJob   = "text:sweep"
	LedgerSweepJob = "ledger:sweep"
	sweepInterval  = time.Hour
)

// TextSweepResult is what one text sweep run did.
type TextSweepResult struct {
	Tenants  int   `json:"tenants"`
	Projects int   `json:"projects"`
	Expired  int64 `json:"expired"`
	// Contents is the contents of split values deleted.
	Contents int64 `json:"contents"`
	// ExpiredScores is the scores that lost their text or comment.
	ExpiredScores int64 `json:"expiredScores"`
	Failed        int   `json:"failed"`
}

// LedgerSweepResult is what one ledger sweep run did.
type LedgerSweepResult struct {
	Tenants      int   `json:"tenants"`
	Environments int   `json:"environments"`
	Trimmed      int64 `json:"trimmed"`
	// Scores is the scores deleted: of trimmed traces and of traces that never arrived.
	Scores int64 `json:"scores"`
	Failed int   `json:"failed"`
}

// Service holds the sweeps.
type Service struct {
	pool *db.Pool
	log  *slog.Logger
	now  func() time.Time
	// orphanPositions is, per environment id, the score id the search for orphan scores goes on from.
	orphanPositions sync.Map
}

// NewService returns a Service on pool and registers its two sweeps as jobs of runner.
func NewService(pool *db.Pool, runner *jobs.Runner, log *slog.Logger) (*Service, error) {
	s := &Service{pool: pool, log: log, now: time.Now}
	for _, j := range []jobs.Job{
		{Name: TextSweepJob, Interval: sweepInterval, Report: func(ctx context.Context) (json.RawMessage, error) { return jobs.Report(s.SweepText(ctx)) }},
		{Name: LedgerSweepJob, Interval: sweepInterval, Report: func(ctx context.Context) (json.RawMessage, error) { return jobs.Report(s.SweepLedger(ctx)) }},
	} {
		if err := runner.Register(j); err != nil {
			return nil, fmt.Errorf("register %s: %w", j.Name, err)
		}
	}
	return s, nil
}

// tenantIDs lists every organization, rotated to start at one that changes every minute.
func (s *Service) tenantIDs(ctx context.Context) ([]string, error) {
	var ids []string
	err := db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (err error) {
		ids, err = readTenantIDs(ctx, tx)
		return err
	})
	return slicesx.Rotate(ids, timekey.Minute(s.now())), err
}

// SweepText expires the text past its retention, in every project of every organization: per organization one
// read-only transaction finds the projects with due text, then each one is expired in batches of one short transaction.
// The text row stays with its key and size, `value` null and `expired_at` set. A content of a split value that no live
// row uses, last seen a day or more before the cutoff, is deleted. A score stays with its number or like
// value, its text value and comment null and `text_expired_at` set. Nothing else is touched.
func (s *Service) SweepText(ctx context.Context) (TextSweepResult, error) {
	var res TextSweepResult
	ids, err := s.tenantIDs(ctx)
	if err != nil {
		return res, err
	}
	for _, tenantID := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := s.sweepTenantText(ctx, tenantID, &res); err != nil {
			res.Failed++
			s.log.Error("text sweep failed for an organization", "tenantId", tenantID, "error", err.Error())
		}
	}
	return res, nil
}

func (s *Service) sweepTenantText(ctx context.Context, tenantID string, res *TextSweepResult) error {
	var due []project
	err := db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) (err error) {
		due, err = readDueProjects(ctx, tx, tenantID)
		return err
	})
	if err != nil {
		return err
	}
	res.Tenants++
	b := budget{left: textBatchesPerTenant}
	for _, p := range due {
		res.Projects++
		for ctx.Err() == nil && b.take() {
			var n expired
			err := db.WithTenant(ctx, s.pool, tenantID, db.Options{ProjectID: p.id}, func(ctx context.Context, tx db.TenantTx) (err error) {
				n, err = expireBatch(ctx, tx, tenantID, p, textBatch)
				return err
			})
			if err != nil {
				return err
			}
			res.Expired += n.texts
			res.Contents += n.contents
			res.ExpiredScores += n.scores
			if max(n.texts, n.contents, n.scores) < textBatch {
				break
			}
		}
	}
	return nil
}

// SweepLedger applies the ledger retention of every environment that has one, in every organization. For each it
// deletes, in bounded batches (one short transaction each, so a cut run resumes at the next one), the span_text and span
// rows at or below the cut, then the ledger events through ctxflow_ledger_trim with the end-user lookup rows of the
// traces the cut removed. The ledger stays a chain: the function stores the (seq, hash) of the last deleted event, so
// the chain can still be checked from there. The scores of a trace go with its last events, and the scores older than the
// retention of a trace that never arrived go too.
func (s *Service) SweepLedger(ctx context.Context) (LedgerSweepResult, error) {
	var res LedgerSweepResult
	ids, err := s.tenantIDs(ctx)
	if err != nil {
		return res, err
	}
	for _, tenantID := range ids {
		if ctx.Err() != nil {
			break
		}
		if err := s.sweepTenantLedger(ctx, tenantID, &res); err != nil {
			res.Failed++
			s.log.Error("ledger sweep failed for an organization", "tenantId", tenantID, "error", err.Error())
		}
	}
	return res, nil
}

func (s *Service) sweepTenantLedger(ctx context.Context, tenantID string, res *LedgerSweepResult) error {
	var cuts []cut
	err := db.WithTenant(ctx, s.pool, tenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) (err error) {
		cuts, err = readDueCuts(ctx, tx, tenantID)
		return err
	})
	if err != nil {
		return err
	}
	res.Tenants++
	b := budget{left: ledgerBatchesPerTenant}
	orphans := budget{left: orphanStepsPerTenant}
	for _, c := range slicesx.Rotate(cuts, timekey.Minute(s.now())) {
		res.Environments++
		trimmed, scores, err := s.trimEnvironment(ctx, tenantID, c, &b, &orphans)
		res.Trimmed += trimmed
		res.Scores += scores
		if err != nil {
			return err
		}
		if trimmed > 0 {
			s.log.Info("ledger trimmed", "tenantId", tenantID, "environmentId", c.environmentID, "trimmed", trimmed)
		}
	}
	return nil
}

// trimEnvironment applies one cut and returns the ledger events and the scores deleted. The rows that come from the
// events go first, so a run that stops half way never leaves a span without its event.
func (s *Service) trimEnvironment(ctx context.Context, tenantID string, c cut, b, orphans *budget) (trimmed, scores int64, err error) {
	for _, t := range []seqTable{tableSpanText, tableSpan} {
		drained, err := s.drain(ctx, tenantID, c, b, seqBatch, func(ctx context.Context, tx db.TenantTx) (int64, error) {
			n, deleted, err := deleteSeqBatch(ctx, tx, tenantID, c, t, seqBatch)
			scores += deleted
			return n, err
		})
		if err != nil || !drained {
			return 0, scores, err
		}
	}
	drained, err := s.drain(ctx, tenantID, c, b, ledgerBatch, func(ctx context.Context, tx db.TenantTx) (int64, error) {
		n, deleted, err := trimBatch(ctx, tx, tenantID, c, ledgerBatch)
		trimmed += int64(n)
		scores += deleted
		return int64(n), err
	})
	if err != nil || !drained {
		return trimmed, scores, err
	}
	// Last, so that a trace whose events this run removed is judged by what is left.
	deleted, err := s.searchOrphanScores(ctx, tenantID, c, orphans)
	return trimmed, scores + deleted, err
}

// searchOrphanScores deletes the old scores of traces that never arrived, one page of old scores per step, and returns
// how many. It goes on from where the last run of this process stopped; a process that starts begins at a random id, so
// that restarts do not keep it in the first pages. After the last page it wraps to the first one.
func (s *Service) searchOrphanScores(ctx context.Context, tenantID string, c cut, b *budget) (deleted int64, err error) {
	after := uuid.NewString()
	if v, ok := s.orphanPositions.Load(c.environmentID); ok {
		after, _ = v.(string)
	}
	wrapped := after == uuid.Nil.String()
	for ctx.Err() == nil && b.take() {
		var n int64
		var last string
		err = db.WithTenant(ctx, s.pool, tenantID, db.Options{ProjectID: c.projectID}, func(ctx context.Context, tx db.TenantTx) (err error) {
			n, last, err = orphanStep(ctx, tx, tenantID, c, after, seqBatch)
			return err
		})
		if err != nil {
			break
		}
		deleted += n
		if last != "" {
			after = last
			continue
		}
		after = uuid.Nil.String()
		if wrapped {
			break
		}
		wrapped = true
	}
	s.orphanPositions.Store(c.environmentID, after)
	return deleted, err
}

// drain runs batch, one transaction scoped to the project of the cut each time, until it returns fewer rows than size.
// False when the budget or the context ended first.
func (s *Service) drain(ctx context.Context, tenantID string, c cut, b *budget, size int64, batch func(context.Context, db.TenantTx) (int64, error)) (bool, error) {
	for {
		if ctx.Err() != nil || !b.take() {
			return false, nil
		}
		var n int64
		err := db.WithTenant(ctx, s.pool, tenantID, db.Options{ProjectID: c.projectID}, func(ctx context.Context, tx db.TenantTx) (err error) {
			n, err = batch(ctx, tx)
			return err
		})
		if err != nil {
			return false, err
		}
		if n < size {
			return true, nil
		}
	}
}
