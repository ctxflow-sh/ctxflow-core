//go:build integration

package analytics

import (
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// isoMs is the time as an API takes it in a query: UTC, milliseconds.
func isoMs(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

// traceRow is a trace of the trace list and spanRow a span of the span list, as these tests read them.
type (
	traceRow struct {
		TraceID  string `json:"traceId"`
		TraceRef string `json:"traceRef"`
	}
	spanRow struct {
		TraceID string `json:"traceId"`
		SpanID  string `json:"spanId"`
	}
)

func (a *accessSuite) receiptWindow(t *testing.T) {
	t.Run("lists a trace and its spans in a window around now, and not in the window of its event time", func(t *testing.T) {
		// T4 happened on day 2 of the scenarios; it is received now, and nothing here moves its receipt time
		env := harness.SeedEnvironment(t, a.w.A.Tenant, "unaligned")
		harness.IngestChunkTurn(t, a.s, env, harness.ChunkTurn4)
		base := "/api/v1/environments/" + env.EnvironmentID
		now := time.Now()
		around := "from=" + isoMs(now.Add(-time.Hour)) + "&to=" + isoMs(now.Add(time.Hour))
		for _, route := range []string{"traces", "spans"} {
			byEvent := harness.OK[page[map[string]any]](t, harness.Get(t, a.s, a.owner, base+"/"+route+"?"+harness.RangeD2.Query()))
			harness.Equal(t, route+" in the window of the event time", byEvent.Items, []map[string]any{})
			byReceipt := harness.OK[page[map[string]any]](t, harness.Get(t, a.s, a.owner, base+"/"+route+"?"+around))
			if len(byReceipt.Items) == 0 {
				t.Errorf("%s in a window around now: none", route)
			}
		}
		traces := harness.OK[page[traceRow]](t, harness.Get(t, a.s, a.owner, base+"/traces?"+around))
		harness.Equal(t, "traces around now", keysOf(traces.Items, func(tr traceRow) string { return tr.TraceID }), []string{harness.ScenarioTraceID(harness.ChunkTurn4)})
	})
}

// keysOf lists the keys the function makes of the items, sorted.
func keysOf[T any](items []T, key func(T) string) []string {
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = key(item)
	}
	slices.Sort(keys)
	return keys
}
