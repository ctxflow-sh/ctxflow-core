//go:build integration

package analyticsaccess

import (
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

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
		base := env.API()
		now := time.Now()
		around := "from=" + harness.ISOText(now.Add(-time.Hour)) + "&to=" + harness.ISOText(now.Add(time.Hour))
		for _, route := range []string{"traces", "spans"} {
			byEvent := harness.OK[harness.Page[map[string]any]](t, harness.Get(t, a.s, a.owner, base+"/"+route+"?"+harness.RangeD2.Query()))
			harness.Equal(t, route+" in the window of the event time", byEvent.Items, []map[string]any{})
			byReceipt := harness.OK[harness.Page[map[string]any]](t, harness.Get(t, a.s, a.owner, base+"/"+route+"?"+around))
			if len(byReceipt.Items) == 0 {
				t.Errorf("%s in a window around now: none", route)
			}
		}
		traces := harness.OK[harness.Page[traceRow]](t, harness.Get(t, a.s, a.owner, base+"/traces?"+around))
		harness.Equal(t, "traces around now", keysOf(traces.Items, func(tr traceRow) string { return tr.TraceID }), []string{harness.ScenarioTraceID(harness.ChunkTurn4)})
	})
}

// keysOf lists the keys the function makes of the items, sorted.
func keysOf[T any](items []T, key func(T) string) []string {
	keys := harness.Pluck(items, key)
	slices.Sort(keys)
	return keys
}
