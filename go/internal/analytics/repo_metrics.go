package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// loadMetricSums is the sums of retrievals with ids, tool calls linked and turns rebuilt over the window, by metric id. The window starts no earlier than the
// retention floor.
func loadMetricSums(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, agent string) (map[string]metricSum, error) {
	p := MetricSumsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(from), ToAt: to, Floor: env.ReceivedFrom(), Agent: ptrx.NilIfZero(agent),
	}
	r, err := New(db.Q(tx)).MetricSums(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("metric sums: %w", err)
	}
	return map[string]metricSum{
		metricRetrievalsWithIDs: {int(r.RetrievalsWithIdsN), int(r.RetrievalsWithIdsD)},
		metricToolCallsLinked:   {int(r.ToolCallsLinkedN), int(r.ToolCallsLinkedD)},
		metricTurnsRebuilt:      {int(r.TurnsRebuiltN), int(r.TurnsRebuiltD)},
	}, nil
}
