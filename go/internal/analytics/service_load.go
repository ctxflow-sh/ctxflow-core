package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// TurnMetrics is the turns of the environment over r, per UTC day of their start and in total, in one snapshot. The
// turns are the ones Health counts over the same range.
func (s *Service) TurnMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out TurnLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		first, end := rangeDays(r.From, r.To)
		readings, err := loadTurnReadings(ctx, tx, env, turnsRead{from: r.From, to: r.To, bucketFrom: first, bucketTo: end, wholeRange: true})
		out = turnLoadOf(readings)
		return err
	})
	return out, err
}

// ModelCallMetrics is the model calls of the environment over r, per day, per provider and model and in total, in one
// snapshot.
func (s *Service) ModelCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out CallLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		readings, err := loadCallReadings(ctx, tx, env, r.From, r.To)
		out = callLoadOf(readings)
		return err
	})
	return out, err
}
