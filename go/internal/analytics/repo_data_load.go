package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The loaders of the data reads: the spans received and the steps of the pipeline runs.

// loadIngestReadings is the spans received in [from, to) and their lag, per UTC day received and in total. The window
// starts no earlier than the retention floor. With a period the days are instead buckets of that size.
func loadIngestReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, period time.Duration) ([]ingestReading, error) {
	rows, err := New(db.Q(tx)).IngestLagFigures(ctx, IngestLagFiguresParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to,
		BucketSeconds: bucketSeconds(period),
	})
	if err != nil {
		return nil, fmt.Errorf("ingest lag figures: %w", err)
	}
	out := make([]ingestReading, len(rows))
	for i, r := range rows {
		out[i] = ingestReading{
			isTotal: r.IsTotal, day: r.Day, spans: int(r.Spans), noEnd: int(r.NoEnd), endsLate: int(r.EndsLate),
			lag: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
		}
	}
	return out, nil
}

// loadStepReadings is the steps of the run spans received in [from, to), per pipeline and step name.
func loadStepReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]stepReading, error) {
	var rows []PipelineStepFiguresRow
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = New(db.Q(tx)).PipelineStepFigures(ctx, PipelineStepFiguresParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("pipeline step figures: %w", err)
	}
	out := make([]stepReading, len(rows))
	for i, r := range rows {
		var pipeline *string
		if r.Named {
			pipeline = &r.Pipeline
		}
		out[i] = stepReading{
			pipeline: pipeline, step: r.Step, runs: int(r.Runs), executions: int(r.Executions),
			latency: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
		}
	}
	return out, nil
}
