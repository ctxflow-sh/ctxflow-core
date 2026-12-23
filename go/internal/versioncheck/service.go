// Package versioncheck asks the license server, at most once a day, whether the running version is outdated,
// unsupported or affected by a security advisory, and keeps the answer for the instance administrators. It sends the
// version of the build and a random id of the instance, nothing else. The license server decides: this package never
// compares versions.
package versioncheck

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// jobName is the job that runs the check.
const jobName = "version:check"

// Service holds the use cases of the version check.
type Service struct {
	pool   *db.Pool
	cfg    Config
	client client
	log    *slog.Logger
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, cfg Config, log *slog.Logger) *Service {
	return &Service{pool: pool, cfg: cfg, client: newClient(cfg.ServerURL), log: log}
}

// RegisterJob adds the check to runner, to run at most once an hour (the turn in the database allows one request a day).
// A check that is off adds nothing.
func (s *Service) RegisterJob(runner *jobs.Runner) error {
	if !s.cfg.Enabled() {
		return nil
	}
	return runner.Register(jobs.Job{Name: jobName, Interval: time.Hour, Run: s.check})
}

// finishTimeout bounds what follows the turn: the request and the write of its outcome. It is well inside the time a
// shutdown waits for the jobs.
const finishTimeout = callTimeout + 3*time.Second

// check asks the license server when a request is due. An answer that cannot be used is logged and keeps the last valid
// one; only a database failure is returned.
func (s *Service) check(ctx context.Context) error {
	pingID, due, err := s.claimDueTurn(ctx)
	if err != nil || !due {
		return err
	}
	// The turn is spent: a process that is told to stop still finishes, or the check would be lost for a day.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	return s.ask(ctx, pingID)
}

// ask sends the request, outside any transaction, and stores what it says.
func (s *Service) ask(ctx context.Context, pingID string) error {
	body, refused := s.client.check(ctx, request{PingID: pingID, Version: s.cfg.Version})
	if refused != nil {
		s.log.Info("version_check.failed", "reason", refused.reason)
		if refused.retryAfter <= 0 {
			return nil
		}
		return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			return postpone(ctx, tx, pingID, refused.retryAfter)
		})
	}
	a, err := parseAnswer(body)
	if err != nil {
		s.log.Info("version_check.failed", "reason", err.Error())
		return nil
	}
	stored, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("encode the version check answer: %w", err)
	}
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return saveAnswer(ctx, tx, pingID, s.cfg.Version, stored)
	})
}

// claimDueTurn takes the turn in its own transaction and returns the id to send when a request is due.
func (s *Service) claimDueTurn(ctx context.Context) (pingID string, due bool, err error) {
	fresh, err := newPingID()
	if err != nil {
		return "", false, err
	}
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		pingID, due, err = takeTurn(ctx, tx, fresh)
		return err
	})
	return pingID, due, err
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

// status is what the instance knows about its version. With no valid answer about the running version checkedAt,
// latest, outdated and supported are nil and advisories is empty.
type status struct {
	enabled        bool
	currentVersion string
	checkedAt      *time.Time
	answer         answer
}

// status reads the database only.
func (s *Service) status(ctx context.Context) (status, error) {
	out := status{enabled: s.cfg.Enabled(), currentVersion: s.cfg.Version}
	if !out.enabled {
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
	if err := json.Unmarshal(stored.Answer, &out.answer); err != nil {
		return status{}, fmt.Errorf("decode the stored version check answer: %w", err)
	}
	out.checkedAt = stored.CheckedAt
	return out, nil
}
