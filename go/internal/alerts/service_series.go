package alerts

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
)

// bucketReading is the figures of the bucket that starts at a time.
type bucketReading func(at time.Time) reading

// seriesReader reads the figures of one family for every bucket of q.window at once.
type seriesReader func(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error)

// seriesReaders is the series reader of each family of the catalogue.
var seriesReaders = map[string]seriesReader{
	familyTurns:      turnSeries,
	familyModelCalls: modelCallSeries,
	familyTools:      toolSeries,
	familyOmissions:  omissionSeries,
	familyIngest:     ingestSeries,
	familySilence:    silenceSeries,
	familyPipelines:  pipelineSeries,
	familyKeys:       keySeries,
}

// readSeries is the value of a condition in each bucket of a plan that ends at to.
func readSeries(ctx context.Context, readers Readers, family string, q readRequest, c Condition, plan seriesPlan, to time.Time) ([]Point, error) {
	read, ok := seriesReaders[family]
	if !ok {
		return nil, fmt.Errorf("alerts: no series reader for the family %q", family)
	}
	buckets := plan.buckets(to)
	q.window = analytics.Range{From: buckets[0], To: to}
	figures, err := read(ctx, readers, q, plan.period)
	if err != nil {
		return nil, fmt.Errorf("read series of %s: %w", family, err)
	}
	out := make([]Point, len(buckets))
	for i, at := range buckets {
		out[i] = Point{At: at, Value: pointOf(c, figures(at))}
	}
	return out, nil
}

// bucket builds the reading of one bucket with fill.
func bucket(fill func(at int64, out *reading)) bucketReading {
	return func(at time.Time) reading {
		out := newReading()
		fill(at.Unix(), &out)
		return out
	}
}

func turnSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	turns, err := readers.TurnSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		setCount(out, metricTurnCount, turns[at].Turns)
		setLatency(out, metricTurnLatency, turns[at].Latency)
	}), err
}

func modelCallSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	calls, err := readers.ModelCallSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		setCount(out, metricCallCount, calls[at].Calls)
		setLatency(out, metricCallLatency, calls[at].Latency)
		setTokens(out, calls[at].Calls, calls[at].Tokens)
	}), err
}

func toolSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	tools, err := readers.ToolCallSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		b := tools[at]
		setCount(out, metricToolCalls, b.Calls)
		setLatency(out, metricToolLatency, b.Latency)
		out.set(metricToolFailures, statCount, float64(b.Failed), 0)
		if b.Calls > 0 {
			out.set(metricToolFailures, statRatio, float64(b.Failed)/float64(b.Calls), b.Calls)
		}
	}), err
}

func omissionSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	omissions, err := readers.OmissionSeries(ctx, q.caller, q.environmentID, q.window, period)
	if err != nil {
		return nil, err
	}
	turns, err := readers.TurnSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		for _, kind := range omissions.Kinds {
			unknown := kind == kindStaleContext && omissions.StaleFrom != nil && at <= omissions.StaleFrom.Unix()
			if !unknown {
				setOmissions(out, kind, omissions.Buckets[at][kind], turns[at].Turns)
			}
		}
	}), err
}

func ingestSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	spans, err := readers.IngestSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		setLatency(out, metricIngestLag, spans[at].Lag)
	}), err
}

// silenceSeries gives each bucket the longest time in it with no span received: the whole bucket, up to the end of the
// window, when none was. An environment that never received anything has no silence to show.
func silenceSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	last, err := readers.LastReceived(ctx, q.caller, q.environmentID)
	if err != nil || last == nil {
		return bucket(func(int64, *reading) {}), err
	}
	quiet, err := readers.SilenceSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		longest, ok := quiet[at]
		if !ok {
			start := time.Unix(at, 0)
			longest = slices.MinFunc([]time.Time{start.Add(period), q.window.To}, time.Time.Compare).Sub(start)
		}
		out.set(metricIngestSilence, statMinutes, longest.Minutes(), 0)
	}), err
}

// pipelineSeries leaves the buckets older than the failed runs that were read with no value.
func pipelineSeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	runs, err := readers.PipelineSeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		if runs.CoveredAfter == nil || at > runs.CoveredAfter.Unix() {
			setCount(out, metricFailedRuns, runs.Buckets[at])
		}
	}), err
}

func keySeries(ctx context.Context, readers Readers, q readRequest, period time.Duration) (bucketReading, error) {
	keys, err := readers.RejectedKeySeries(ctx, q.caller, q.environmentID, q.window, period)
	return bucket(func(at int64, out *reading) {
		setCount(out, metricRejectedKeys, keys[at])
	}), err
}
