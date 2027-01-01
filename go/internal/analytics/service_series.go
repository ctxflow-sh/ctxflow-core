package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// The readings of the alerts per bucket of time. Each one is the window reading of the same name with the units grouped
// by the bucket of the time they were received, instead of one window per bucket. A bucket is keyed by its start in
// epoch seconds (a multiple of the period); one with no unit is absent.

// byBucket keys the days of a series read by the start of their bucket.
func byBucket[T TurnDayLoad | CallDayLoad | IngestDayLoad](days []T, label func(T) string) (map[int64]T, error) {
	out := make(map[int64]T, len(days))
	for _, d := range days {
		at, err := bucketStart(label(d))
		if err != nil {
			return nil, err
		}
		out[at] = d
	}
	return out, nil
}

// TurnSeries is TurnMetrics per bucket of period.
func (s *Service) TurnSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]TurnDayLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		readings, err := loadTurnReadings(ctx, tx, env, turnsRead{from: r.From, to: r.To, bucketFrom: r.From, bucketTo: r.To, wholeRange: true, period: period})
		if err != nil {
			return err
		}
		out, err = byBucket(turnLoadOf(readings).Days, func(d TurnDayLoad) string { return d.Day })
		return err
	})
	return out, err
}

// ModelCallSeries is ModelCallMetrics per bucket of period.
func (s *Service) ModelCallSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]CallDayLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		readings, err := loadCallReadings(ctx, tx, env, r.From, r.To, "", period)
		if err != nil {
			return err
		}
		out, err = byBucket(callLoadOf(readings).Days, func(d CallDayLoad) string { return d.Day })
		return err
	})
	return out, err
}

// ToolCallBucket is the tool calls of one bucket, and the failed ones.
type ToolCallBucket struct {
	Calls, Failed int
	Latency       *Latency
}

// ToolCallSeries is ToolCallMetrics per bucket of period.
func (s *Service) ToolCallSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]ToolCallBucket, err error) {
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) error {
		out = map[int64]ToolCallBucket{}
		if windowWhysOf(present, false).failedTools != nil {
			return nil
		}
		units, err := loadUnitReadings(ctx, tx, env, r.From, r.To, period)
		if err != nil {
			return err
		}
		for _, u := range units {
			if u.unit != unitTool || !u.byDay || u.day == "" {
				continue
			}
			at, err := bucketStart(u.day)
			if err != nil {
				return err
			}
			out[at] = ToolCallBucket{Calls: u.calls, Failed: u.bad, Latency: latencyOf(u.calls, u.latency)}
		}
		return nil
	})
	return out, err
}

// OmissionSeries is the omissions per kind and bucket. Kinds are the ones that can be counted; a kind has 0 in a bucket
// it is not in. StaleFrom is set when the newest items alone could be judged: stale context is known only after it.
type OmissionSeries struct {
	Kinds     []string
	Buckets   map[int64]map[string]int
	StaleFrom *time.Time
}

// OmissionSeries is the counts of OmissionSummary per bucket of period.
func (s *Service) OmissionSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out OmissionSeries, err error) {
	q := OmissionQuery{From: r.From, To: r.To}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		scope, err := omissionScopeOf(ctx, tx, env, q, StaleContextOptions{ItemDays: true, ItemPeriod: period})
		if err != nil {
			return err
		}
		out.Kinds = availableKinds(scope.reasons)
		counts, err := sliceCounts(ctx, tx, env, scope.window, out.Kinds, period)
		if err != nil {
			return err
		}
		out.Buckets = counts.buckets
		if scope.stale == nil {
			return nil
		}
		if scope.stale.Coverage.Truncated {
			out.StaleFrom = scope.stale.UnevaluatedUntil
		}
		return addStaleBuckets(&out, scope.stale.ItemDays)
	})
	return out, err
}

// addStaleBuckets puts the stale items of each bucket among the counts.
func addStaleBuckets(out *OmissionSeries, items []StaleContextItemDay) error {
	if out.Buckets == nil {
		out.Buckets = map[int64]map[string]int{}
	}
	for _, d := range items {
		at, err := bucketStart(d.Day)
		if err != nil {
			return err
		}
		if out.Buckets[at] == nil {
			out.Buckets[at] = map[string]int{}
		}
		out.Buckets[at]["stale_context"] = d.Stale
	}
	return nil
}

// IngestSeries is IngestMetrics per bucket of period.
func (s *Service) IngestSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]IngestDayLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		readings, err := loadIngestReadings(ctx, tx, env, r.From, r.To, period)
		if err != nil {
			return err
		}
		out, err = byBucket(ingestLoadOf(true, readings).Days, func(d IngestDayLoad) string { return d.Day })
		return err
	})
	return out, err
}

// FailedRunSeries is the failed pipeline runs per bucket of their start. Only the newest failed runs of a range are
// read: CoveredAfter is set when there are more, and then the count is known only after it.
type FailedRunSeries struct {
	Buckets      map[int64]int
	CoveredAfter *time.Time
}

// PipelineSeries is the failed runs of PipelineMetrics per bucket of period.
func (s *Service) PipelineSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out FailedRunSeries, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out = FailedRunSeries{Buckets: map[int64]int{}}
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		instrumented, err := loadInstrumented(ctx, tx, env)
		if err != nil || !instrumented {
			return err
		}
		failed, err := readFailedRuns(ctx, tx, env, r)
		if err != nil {
			return err
		}
		for _, start := range failed.starts {
			out.Buckets[bucketOf(start, period)]++
		}
		if failed.cut {
			out.CoveredAfter = new(failed.coveredAfter)
		}
		return nil
	})
	return out, err
}

// SilenceSeries is, at the end of each bucket of r, the time since the last span received; see loadSilenceBuckets.
func (s *Service) SilenceSeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]time.Duration, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = loadSilenceBuckets(ctx, tx, env, r, period)
		return err
	})
	return out, err
}

// RejectedKeySeries is RejectedKeys per bucket of period.
func (s *Service) RejectedKeySeries(ctx context.Context, c tenant.Context, environmentID string, r Range, period time.Duration) (out map[int64]int, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = loadRejectedKeyBuckets(ctx, tx, env, r, period)
		return err
	})
	return out, err
}
