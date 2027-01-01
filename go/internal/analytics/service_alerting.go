package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// The two readings of an environment that no view shows and the alerts need.

// LastReceived is when the newest span of the environment was received, nil when none was.
func (s *Service) LastReceived(ctx context.Context, c tenant.Context, environmentID string) (out *time.Time, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = loadLastReceived(ctx, tx, env)
		return err
	})
	return out, err
}

// RejectedKeys is the keys of the environment whose last rejection is in r. Only the last rejection of a key is stored.
func (s *Service) RejectedKeys(ctx context.Context, c tenant.Context, environmentID string, r Range) (out int, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = countRejectedKeys(ctx, tx, env, r.From, r.To)
		return err
	})
	return out, err
}
