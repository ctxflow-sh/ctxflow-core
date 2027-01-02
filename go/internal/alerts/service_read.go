package alerts

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Readers is the readings of an environment the rules are evaluated on; the analytics service implements it, so a rule
// sees the numbers the views show.
type Readers interface {
	TurnMetrics(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range) (analytics.TurnLoad, error)
	ModelCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, groupBy string) (analytics.CallLoad, error)
	ToolCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range) (analytics.ToolCallLoad, error)
	OmissionSummary(ctx context.Context, c tenant.Context, environmentID string, q analytics.OmissionQuery) (analytics.OmissionSummary, error)
	IngestMetrics(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range) (analytics.IngestLoad, error)
	PipelineMetrics(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range) (analytics.PipelineLoad, error)
	LastReceived(ctx context.Context, c tenant.Context, environmentID string) (*time.Time, error)
	RejectedKeys(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range) (int, error)
	SeriesReaders
}

// SeriesReaders is the same readings per bucket of time, each one a single read over the whole range.
type SeriesReaders interface {
	TurnSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]analytics.TurnDayLoad, error)
	ModelCallSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]analytics.CallDayLoad, error)
	ToolCallSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]analytics.ToolCallBucket, error)
	OmissionSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (analytics.OmissionSeries, error)
	IngestSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]analytics.IngestDayLoad, error)
	PipelineSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (analytics.FailedRunSeries, error)
	SilenceSeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]time.Duration, error)
	RejectedKeySeries(ctx context.Context, c tenant.Context, environmentID string, r analytics.Range, period time.Duration) (map[int64]int, error)
}

// readRequest is one reading: an environment and a window.
type readRequest struct {
	caller        tenant.Context
	environmentID string
	window        analytics.Range
}

// familyReader reads the figures of one family into out.
type familyReader func(ctx context.Context, readers Readers, q readRequest, out *reading) error

// familyReaders is the reader of each family of the catalogue.
var familyReaders = map[string]familyReader{
	familyTurns:      readTurns,
	familyModelCalls: readModelCalls,
	familyTools:      readTools,
	familyOmissions:  readOmissions,
	familyIngest:     readIngest,
	familySilence:    readSilence,
	familyPipelines:  readPipelines,
	familyKeys:       readKeys,
}

// readFamily reads one family of an environment over the window that ends at to.
func readFamily(ctx context.Context, readers Readers, family string, c tenant.Context, environmentID string, window time.Duration, to time.Time) (reading, error) {
	read, ok := familyReaders[family]
	if !ok {
		return reading{}, fmt.Errorf("alerts: no reader for the family %q", family)
	}
	out := newReading()
	q := readRequest{caller: c, environmentID: environmentID, window: analytics.Range{From: to.Add(-window), To: to}}
	if err := read(ctx, readers, q, &out); err != nil {
		return reading{}, fmt.Errorf("read %s: %w", family, err)
	}
	return out, nil
}

func setCount(out *reading, metric string, n int) { out.set(metric, statCount, float64(n), n) }

func setLatency(out *reading, metric string, l *analytics.Latency) {
	if l == nil {
		return
	}
	for stat, value := range map[string]float64{statAvg: l.AvgMs, statP95: l.P95Ms, statP99: l.P99Ms, statMax: l.MaxMs} {
		out.set(metric, stat, value, l.Measured)
	}
}

// valueOr is the value of a figure, or none when it has no value: a count of nothing is 0.
func valueOr[T any](f analytics.Figure[T], none T) T {
	if f.Value == nil {
		return none
	}
	return *f.Value
}

func readTurns(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	load, err := readers.TurnMetrics(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	setCount(out, metricTurnCount, load.Turns)
	setLatency(out, metricTurnLatency, load.Latency.Value)
	return nil
}

func readModelCalls(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	load, err := readers.ModelCallMetrics(ctx, q.caller, q.environmentID, q.window, "")
	if err != nil {
		return err
	}
	calls := valueOr(load.Calls, 0)
	setCount(out, metricCallCount, calls)
	setLatency(out, metricCallLatency, load.Latency.Value)
	setTokens(out, calls, load.Tokens.Value)
	return nil
}

// setTokens sets the token figures: with no call they are 0; else a side no call reports is not measured, and the sum
// needs one of the two.
func setTokens(out *reading, calls int, t *analytics.Tokens) {
	if calls == 0 {
		for _, stat := range []string{statSum, statIn, statOut} {
			out.set(metricCallTokens, stat, 0, 0)
		}
		return
	}
	if t == nil || (t.In == nil && t.Out == nil) {
		return
	}
	sum := 0
	for stat, side := range map[string]*int{statIn: t.In, statOut: t.Out} {
		if side != nil {
			sum += *side
			out.set(metricCallTokens, stat, float64(*side), t.Measured)
		}
	}
	out.set(metricCallTokens, statSum, float64(sum), t.Measured)
}

func readTools(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	calls, err := readers.ToolCallMetrics(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	setCount(out, metricToolCalls, valueOr(calls.Calls, 0))
	setLatency(out, metricToolLatency, calls.Latency.Value)
	failed := calls.Failed
	out.set(metricToolFailures, statCount, float64(valueOr(failed, analytics.Ratio{}).Numerator), 0)
	if r := failed.Value; r != nil {
		out.set(metricToolFailures, statRatio, r.Ratio, r.Denominator)
	}
	return nil
}

// readOmissions reads the omissions per kind; the ratio of a kind is its omissions per turn.
func readOmissions(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	summary, err := readers.OmissionSummary(ctx, q.caller, q.environmentID, analytics.OmissionQuery{
		From: q.window.From, To: q.window.To,
	})
	if err != nil {
		return err
	}
	turns, err := readers.TurnMetrics(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	for _, kind := range summary.Kinds {
		if kind.Count != nil {
			setOmissions(out, kind.Kind, *kind.Count, turns.Turns)
		}
	}
	return nil
}

// setOmissions sets the figures of a kind of omission over a number of turns.
func setOmissions(out *reading, kind string, count, turns int) {
	out.set(omissionMetric(kind), statCount, float64(count), 0)
	if turns > 0 {
		out.set(omissionMetric(kind), statRatio, float64(count)/float64(turns), turns)
	}
}

func readIngest(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	load, err := readers.IngestMetrics(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	setLatency(out, metricIngestLag, load.Lag.Value)
	return nil
}

func readSilence(ctx context.Context, readers Readers, q readRequest, out *reading) (err error) {
	out.lastReceived, err = readers.LastReceived(ctx, q.caller, q.environmentID)
	return err
}

func readPipelines(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	load, err := readers.PipelineMetrics(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	setCount(out, metricFailedRuns, valueOr(load.Failed, analytics.Ratio{}).Numerator)
	return nil
}

func readKeys(ctx context.Context, readers Readers, q readRequest, out *reading) error {
	n, err := readers.RejectedKeys(ctx, q.caller, q.environmentID, q.window)
	if err != nil {
		return err
	}
	setCount(out, metricRejectedKeys, n)
	return nil
}
