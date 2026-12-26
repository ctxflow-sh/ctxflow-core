// Package versioncheck asks the ctxflow hub, at most once a day, whether the running version is outdated,
// unsupported or affected by a security advisory, and keeps the answer for the instance administrators. It sends the
// version of the build and a random id of the instance, nothing else. The hub decides: this package never
// compares versions.
package versioncheck

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// JobName is the job that runs the check.
// JobName is the name of the job of the check.
const JobName = "version:check"

// Service holds the use cases of the version check.
type Service struct {
	pool   *db.Pool
	cfg    Config
	client client
	log    *slog.Logger
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, cfg Config, log *slog.Logger) *Service {
	return &Service{pool: pool, cfg: cfg, client: newClient(cfg.Hub), log: log}
}

// RegisterJob adds the check to runner, to run at most once an hour (the turn in the database allows one request a day).
// A check that is off adds nothing.
func (s *Service) RegisterJob(runner *jobs.Runner) error {
	if !s.cfg.Enabled() {
		return nil
	}
	return runner.Register(jobs.Job{Name: JobName, Interval: time.Hour, Run: s.check})
}

// finishTimeout bounds what follows the turn: the request and the write of its outcome. It is well inside the time a
// shutdown waits for the jobs.
const finishTimeout = callTimeout + 3*time.Second

// check asks the hub when a request is due. An answer that cannot be used is logged and keeps the last valid
// one; only a database failure is returned.
func (s *Service) check(ctx context.Context) error {
	turn, due, err := s.claimDueTurn(ctx)
	if err != nil {
		return err
	}
	if !due {
		s.log.Info("version check not due: no request was made", "nextCheckAt", wire.ISO(turn.NextCheckAt))
		return nil
	}
	// The turn is spent: a process that is told to stop still finishes, or the check would be lost for a day.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	return s.ask(ctx, turn)
}

// ask sends the request, outside any transaction, and stores what it says.
func (s *Service) ask(ctx context.Context, turn ClaimTurnRow) error {
	body, refused := s.client.check(ctx, request{PingID: turn.PingID, Version: s.cfg.Version})
	if refused != nil {
		next := turn.NextCheckAt
		var err error
		if refused.retryAfter > 0 {
			err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
				next, err = postpone(ctx, tx, turn.PingID, refused.retryAfter, next)
				return err
			})
		}
		s.logFailure(refused.reason, next)
		return err
	}
	a, err := parseAnswer(body)
	if err != nil {
		s.logFailure(err.Error(), turn.NextCheckAt)
		return nil
	}
	stored, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("encode the version check answer: %w", err)
	}
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return saveAnswer(ctx, tx, turn.PingID, s.cfg.Version, stored)
	})
}

// logFailure writes the one line of a check that gave no usable answer.
func (s *Service) logFailure(reason string, next time.Time) {
	s.log.Info("version check failed: the last valid answer, if any, is kept and the next check waits until nextCheckAt",
		"hub", hubName(s.cfg.Hub), "reason", oneLine(reason), "nextCheckAt", wire.ISO(next))
}

// oneLine keeps a reason made of several errors on one line of the log.
func oneLine(reason string) string {
	return strings.ReplaceAll(reason, "\n", "; ")
}

// claimDueTurn takes the turn in its own transaction. With a request due it returns the id to send; in both cases the row
// says when the following request is due.
func (s *Service) claimDueTurn(ctx context.Context) (turn ClaimTurnRow, due bool, err error) {
	fresh, err := newPingID()
	if err != nil {
		return ClaimTurnRow{}, false, err
	}
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		turn, due, err = takeTurn(ctx, tx, fresh)
		if err != nil || due {
			return err
		}
		stored, err := readState(ctx, tx)
		turn.NextCheckAt = stored.NextCheckAt
		return err
	})
	return turn, due, err
}

func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}

// newPingID is 32 random bytes in base64url.
func newPingID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random ping id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Release is a released version of the core.
type Release struct {
	Version     string
	NotesURL    string
	PublishedAt time.Time
}

// Status is what the instance knows about its version. With no valid answer about the running version CheckedAt and
// Latest are nil, Outdated and Unsupported false and Advisories empty.
type Status struct {
	CurrentVersion string
	CheckedAt      *time.Time
	Latest         *Release
	Outdated       bool
	Unsupported    bool
	// Advisories are the security advisories that affect the running version, most severe first.
	Advisories []Advisory
	// UpgradeURL is the upgrade guide of Latest.
	UpgradeURL string
}

// Status reads the database only. A stored answer that does not pass the checks of a received one counts as no answer.
func (s *Service) Status(ctx context.Context) (Status, error) {
	out := Status{CurrentVersion: s.cfg.Version, UpgradeURL: upgradeURL("")}
	if !s.cfg.Enabled() {
		return out, nil
	}
	var stored GetStateRow
	err := db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (err error) {
		stored, err = readState(ctx, tx)
		return err
	})
	if err != nil || stored.CheckedVersion == nil || *stored.CheckedVersion != s.cfg.Version {
		return out, err
	}
	a, err := parseAnswer(stored.Answer)
	if err != nil {
		s.log.Warn("version check: the stored answer cannot be used, so there is no notice until the next valid one",
			"reason", oneLine(err.Error()))
		return out, nil
	}
	out.CheckedAt, out.Advisories = stored.CheckedAt, a.Advisories
	out.Outdated = a.Outdated != nil && *a.Outdated
	out.Unsupported = a.Supported != nil && !*a.Supported
	if r := a.Latest; r != nil {
		out.Latest = &Release{Version: r.Version, NotesURL: r.NotesURL, PublishedAt: time.Unix(*r.PublishedAt, 0).UTC()}
		out.UpgradeURL = upgradeURL(r.Version)
	}
	return out, nil
}
