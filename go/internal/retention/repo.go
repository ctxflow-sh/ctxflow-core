package retention

import (
	"context"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// project is a project and the days its text is kept.
type project struct {
	id   string
	days int32
}

// cut is an environment with a ledger retention, its days and the highest seq of its ledger to delete.
type cut struct {
	projectID     string
	environmentID string
	upTo          int64
	days          int32
}

func readTenantIDs(ctx context.Context, tx db.Unscoped) ([]string, error) {
	ids, err := New(db.Q(tx)).ListTenantIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	return ids, nil
}

// readDueProjects lists the projects of the tenant with text past their retention, one probe each.
func readDueProjects(ctx context.Context, tx db.TenantTx, tenantID string) ([]project, error) {
	q := New(db.Q(tx))
	rows, err := q.ListTextRetentions(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list text retentions: %w", err)
	}
	var out []project
	for _, r := range rows {
		if err := tx.InProject(ctx, r.ID); err != nil {
			return nil, err
		}
		due, err := q.HasDueText(ctx, HasDueTextParams{TenantID: tenantID, ProjectID: r.ID, Days: r.TextRetentionDays})
		if err != nil {
			return nil, fmt.Errorf("probe due text: %w", err)
		}
		if due {
			out = append(out, project{id: r.ID, days: r.TextRetentionDays})
		}
	}
	return out, nil
}

// expired is the rows of each kind that lost their text, and the contents deleted.
type expired struct{ texts, contents, scores int64 }

// expireBatch expires one batch of the project's span text and one of its score texts past their retention, and deletes
// one batch of the contents that are left unused; the transaction is in the project.
func expireBatch(ctx context.Context, tx db.TenantTx, tenantID string, p project, limit int32) (out expired, err error) {
	q := New(db.Q(tx))
	out.texts, err = q.ExpireText(ctx, ExpireTextParams{TenantID: tenantID, ProjectID: p.id, Days: p.days, Batch: limit})
	if err != nil {
		return expired{}, fmt.Errorf("expire text: %w", err)
	}
	// After the rows, so that a content whose last live row just expired goes now when it is old enough.
	out.contents, err = q.DeleteExpiredContents(ctx, DeleteExpiredContentsParams{TenantID: tenantID, ProjectID: p.id, Days: p.days, Batch: limit})
	if err != nil {
		return expired{}, fmt.Errorf("delete expired contents: %w", err)
	}
	out.scores, err = q.ExpireScoreText(ctx, ExpireScoreTextParams{TenantID: tenantID, ProjectID: p.id, Days: p.days, Batch: limit})
	if err != nil {
		return expired{}, fmt.Errorf("expire score text: %w", err)
	}
	return out, nil
}

// presentRetention is the retention of the environment of c in days, 0 when it has none now, locked until the
// transaction ends: a cut is read before the batches run, and the retention may have changed since.
func presentRetention(ctx context.Context, q *Queries, tenantID string, c cut) (int32, error) {
	days, err := q.LockRetention(ctx, LockRetentionParams{TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID})
	if errors.Is(err, db.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the ledger retention: %w", err)
	}
	if days == nil {
		return 0, nil
	}
	return *days, nil
}

// orphanStep examines at most limit old scores after the id `after` and deletes the ones whose trace never arrived. It
// returns how many it deleted and the last id it examined, empty when no old score is left after it. The transaction is
// in the project.
func orphanStep(ctx context.Context, tx db.TenantTx, tenantID string, c cut, after string, limit int32) (deleted int64, last string, err error) {
	q := New(db.Q(tx))
	days, err := presentRetention(ctx, q, tenantID, c)
	if err != nil || days == 0 {
		return 0, "", err
	}
	ids, err := q.ListOldScoreIDs(ctx, ListOldScoreIDsParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, Days: days, After: after, Batch: limit,
	})
	if err != nil {
		return 0, "", fmt.Errorf("list old scores: %w", err)
	}
	if len(ids) == 0 {
		return 0, "", nil
	}
	deleted, err = q.DeleteOrphanScores(ctx, DeleteOrphanScoresParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, Ids: ids,
	})
	if err != nil {
		return 0, "", fmt.Errorf("delete orphan scores: %w", err)
	}
	if len(ids) == int(limit) {
		last = ids[len(ids)-1]
	}
	return deleted, last, nil
}

// readDueCuts lists the environments of the tenant whose ledger or scores have rows to delete, with the cut of each.
func readDueCuts(ctx context.Context, tx db.TenantTx, tenantID string) ([]cut, error) {
	q := New(db.Q(tx))
	envs, err := q.ListLedgerRetentions(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list ledger retentions: %w", err)
	}
	var out []cut
	for _, e := range envs {
		if e.LedgerRetentionDays == nil {
			continue
		}
		if err := tx.InProject(ctx, e.ProjectID); err != nil {
			return nil, err
		}
		row, err := q.LedgerCut(ctx, LedgerCutParams{
			TenantID: tenantID, ProjectID: e.ProjectID, EnvironmentID: e.ID, Days: *e.LedgerRetentionDays,
		})
		if err != nil {
			return nil, fmt.Errorf("find the ledger cut: %w", err)
		}
		if row.Due || row.OldScores {
			out = append(out, cut{projectID: e.ProjectID, environmentID: e.ID, upTo: row.CutSeq, days: *e.LedgerRetentionDays})
		}
	}
	return out, nil
}

// seqTable is a table whose rows go with the ledger events they came from, in the order they are deleted.
type seqTable int

const (
	tableSpanText seqTable = iota
	tableSpan
)

// deleteSeqBatch deletes one batch of the rows of t with seq at or below the cut; the transaction is in the project.
// Of spans it also deletes the scores of the conversations that are left with none, and returns how many scores.
func deleteSeqBatch(ctx context.Context, tx db.TenantTx, tenantID string, c cut, t seqTable, limit int32) (rows, scores int64, err error) {
	q := New(db.Q(tx))
	if t == tableSpanText {
		n, err := deleteSpanTexts(ctx, q, tenantID, c, limit)
		return n, 0, err
	}
	spans, err := q.DeleteSpanBatch(ctx, DeleteSpanBatchParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("delete spans: %w", err)
	}
	// As in trimBatch, no score goes for an environment that no longer has a retention.
	if days, err := presentRetention(ctx, q, tenantID, c); err != nil || days == 0 || len(spans.Conversations) == 0 {
		return spans.Deleted, 0, err
	}
	scores, err = q.DeleteEndedConversationScores(ctx, DeleteEndedConversationScoresParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, Conversations: spans.Conversations,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("delete the scores of trimmed conversations: %w", err)
	}
	return spans.Deleted, scores, nil
}

// deleteSpanTexts deletes one batch of the span_text rows of the cut, then the contents that those rows leave unused,
// and returns how many rows.
func deleteSpanTexts(ctx context.Context, q *Queries, tenantID string, c cut, limit int32) (int64, error) {
	texts, err := q.DeleteSpanTextBatch(ctx, DeleteSpanTextBatchParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("delete span text: %w", err)
	}
	if len(texts.Hashes) == 0 {
		return texts.Deleted, nil
	}
	err = q.LockContents(ctx, LockContentsParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, Hashes: texts.Hashes,
	})
	if err != nil {
		return 0, fmt.Errorf("lock unused contents: %w", err)
	}
	err = q.DeleteUnusedContents(ctx, DeleteUnusedContentsParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, Hashes: texts.Hashes,
	})
	if err != nil {
		return 0, fmt.Errorf("delete unused contents: %w", err)
	}
	return texts.Deleted, nil
}

// deleteTrimmed deletes what hangs from the traces that the next ledger batch leaves with no event, the queue items
// before the scores (the lock order of a save), and returns how many scores.
func deleteTrimmed(ctx context.Context, q *Queries, tenantID string, c cut, limit int32) (int64, error) {
	traces, err := q.ListTrimmedTraces(ctx, ListTrimmedTracesParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("list trimmed traces: %w", err)
	}
	err = q.DeleteTrimmedQueueItems(ctx, DeleteTrimmedQueueItemsParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, TraceIds: traces,
	})
	if err != nil {
		return 0, fmt.Errorf("delete the queue items of trimmed traces: %w", err)
	}
	scores, err := q.DeleteTrimmedScores(ctx, DeleteTrimmedScoresParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, TraceIds: traces,
	})
	if err != nil {
		return 0, fmt.Errorf("delete the scores of trimmed traces: %w", err)
	}
	return scores, nil
}

// trimBatch deletes one batch of the ledger events of the cut, with the scores and the end-user lookup rows of the
// traces the cut removed, in the same transaction. It returns the events and the scores deleted.
func trimBatch(ctx context.Context, tx db.TenantTx, tenantID string, c cut, limit int32) (int32, int64, error) {
	q := New(db.Q(tx))
	// Nothing is trimmed for an environment that no longer has a retention, so no score goes either.
	if days, err := presentRetention(ctx, q, tenantID, c); err != nil || days == 0 {
		return 0, 0, err
	}
	if err := q.LockEnvironmentQueues(ctx, LockEnvironmentQueuesParams{TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID}); err != nil {
		return 0, 0, fmt.Errorf("lock annotation queues: %w", err)
	}
	scores, err := deleteTrimmed(ctx, q, tenantID, c, limit)
	if err != nil {
		return 0, 0, err
	}
	n, err := q.TrimLedger(ctx, TrimLedgerParams{
		TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID, UpTo: c.upTo, Batch: limit,
	})
	if err != nil {
		return 0, 0, fmt.Errorf("trim ledger: %w", err)
	}
	if err := q.TrimEndUserTraces(ctx, TrimEndUserTracesParams{TenantID: tenantID, ProjectID: c.projectID, EnvironmentID: c.environmentID}); err != nil {
		return 0, 0, fmt.Errorf("trim end-user traces: %w", err)
	}
	return n, scores, nil
}
