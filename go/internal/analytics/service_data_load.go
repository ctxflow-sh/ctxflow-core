package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// IngestMetrics is the spans received by the environment over r and their ingest lag, per UTC day received and in
// total, in one snapshot. The spans are the ones Health counts as received over the same range.
func (s *Service) IngestMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out IngestLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		ever, err := loadIngestEver(ctx, tx, env)
		if err != nil {
			return err
		}
		readings, err := loadIngestReadings(ctx, tx, env, r.From, r.To, 0)
		out = ingestLoadOf(ever, readings)
		return err
	})
	return out, err
}

// PipelineMetrics is the pipeline runs of the environment over r, per UTC day and in total, the failed ones and the
// steps, in one snapshot. The runs and the failed runs are the ones of Health over the same range.
func (s *Service) PipelineMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out PipelineLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		instrumented, err := loadInstrumented(ctx, tx, env)
		if err != nil {
			return err
		}
		if !instrumented {
			out = uninstrumentedPipelineLoad(signalGuidePath(SignalIndexWrites))
			return nil
		}
		counts, outside, err := loadRunCounts(ctx, tx, env, r.From, r.To)
		if err != nil {
			return err
		}
		failed, err := readFailedRuns(ctx, tx, env, r)
		if err != nil {
			return err
		}
		steps, err := loadStepReadings(ctx, tx, env, r.From, r.To)
		out = pipelineLoadOf(counts, outside, failed, steps)
		return err
	})
	return out, err
}
