package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Temporary stand-ins for the metrics reader (removed when the metrics branch is merged).
type MetricsQuery struct {
	Range
	Agent *string
}
type MetricResult struct {
	ID          string
	Status      string
	Numerator   *int
	Denominator *int
	Reason      *string
	UnlockedBy  *string
}

func environmentMetricsIn(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery, c6 *C6Aggregate, only []string) ([]MetricResult, error) {
	panic("stub")
}
