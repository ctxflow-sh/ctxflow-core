package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// loadMetricSums is the sums of M3, M4 and M5 over the window, by metric id. The window starts no earlier than the
// retention floor.
func loadMetricSums(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, agent string) (map[string]metricSum, error) {
	p := MetricSumsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(from), ToAt: to, Floor: env.ReceivedFrom(),
	}
	if agent != "" {
		p.Agent = &agent
	}
	r, err := New(db.Q(tx)).MetricSums(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("metric sums: %w", err)
	}
	return map[string]metricSum{
		"M3": {int(r.M3N), int(r.M3D)}, "M4": {int(r.M4N), int(r.M4D)}, "M5": {int(r.M5N), int(r.M5D)},
	}, nil
}
