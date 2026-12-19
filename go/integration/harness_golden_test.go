//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// replayStartMs is the instant t = 0 of a golden replay (2027-01-15T10:00:00Z), in ms since the epoch.
var replayStartMs = time.Date(2027, 1, 15, 10, 0, 0, 0, time.UTC).UnixMilli()

// ReadGolden reads the golden of the core's semconv sync (tests/fixtures/conformance/<name>.golden.json) as decoded JSON.
func ReadGolden(t testing.TB, name string) any {
	t.Helper()
	var golden any
	if err := json.Unmarshal(ReadFile(t, "tests/fixtures/conformance/"+name+".golden.json"), &golden); err != nil {
		t.Fatalf("golden %s: %v", name, err)
	}
	return golden
}

// Replay is a golden turned into an OTLP/JSON request.
type Replay struct {
	// Body is the request body.
	Body map[string]any

	spans, traces map[string]string
}

// SpanID is the fresh id the replay used for a golden span id.
func (r Replay) SpanID(goldenID string) string { return fresh(r.spans, goldenID, 8) }

// TraceID is the fresh id the replay used for a golden trace id.
func (r Replay) TraceID(goldenID string) string { return fresh(r.traces, goldenID, 16) }

// ReplayGolden replays an SDK conformance golden as an OTLP/JSON request (edge docs/sdk-spec.md section 7.6). Ids:
// every golden trace and span id gets a fresh random one, the same for the same golden id, so two replays never
// collide. Times: a golden has none; they come from the tree parentSpanId defines, depth first with the children in
// file order, a counter t that starts at 0 and a fixed instant: entering a span sets its start to T0 + t ms (then
// t + 1), leaving it (after its children) its end (then t + 1), so a parent encloses its children and siblings do not
// overlap. The golden is changed in place.
func ReplayGolden(t testing.TB, golden any) Replay {
	t.Helper()
	root := asObject(t, golden)
	var all []map[string]any
	for _, rs := range asList(t, root["resourceSpans"]) {
		for _, ss := range asList(t, asObject(t, rs)["scopeSpans"]) {
			for _, sp := range asList(t, asObject(t, ss)["spans"]) {
				all = append(all, asObject(t, sp))
			}
		}
	}
	timed := goldenTimes(all)
	r := Replay{Body: root, spans: map[string]string{}, traces: map[string]string{}}
	for _, sp := range all {
		spanID, parent, traceID := text(sp, "spanId"), text(sp, "parentSpanId"), text(sp, "traceId")
		sp["traceId"], sp["spanId"] = r.TraceID(traceID), r.SpanID(spanID)
		sp["parentSpanId"] = ""
		if parent != "" {
			sp["parentSpanId"] = r.SpanID(parent)
		}
		sp["startTimeUnixNano"], sp["endTimeUnixNano"] = timed[spanID][0], timed[spanID][1]
	}
	return r
}

// goldenTimes gives each span (by golden id) its start and end in nanoseconds, from the tree.
func goldenTimes(all []map[string]any) map[string][2]string {
	ids := map[string]bool{}
	for _, s := range all {
		ids[text(s, "spanId")] = true
	}
	children := map[string][]map[string]any{}
	var roots []map[string]any
	for _, s := range all {
		if parent := text(s, "parentSpanId"); parent == "" || !ids[parent] {
			roots = append(roots, s)
		} else {
			children[parent] = append(children[parent], s)
		}
	}
	timed := map[string][2]string{}
	tick := int64(0)
	ns := func(step int64) string { return strconv.FormatInt((replayStartMs+step)*1_000_000, 10) }
	var walk func(s map[string]any)
	walk = func(s map[string]any) {
		start := tick
		tick++
		for _, c := range children[text(s, "spanId")] {
			walk(c)
		}
		timed[text(s, "spanId")] = [2]string{ns(start), ns(tick)}
		tick++
	}
	for _, r := range roots {
		walk(r)
	}
	return timed
}

// fresh returns the random hex id of n bytes bound to id, making it on first use.
func fresh(known map[string]string, id string, n int) string {
	if v, ok := known[id]; ok {
		return v
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("integration: " + err.Error())
	}
	known[id] = hex.EncodeToString(b)
	return known[id]
}

// text is the string value of key in m, or "" when it has none.
func text(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func asObject(t testing.TB, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("golden: want an object, got %T", v)
	}
	return m
}

func asList(t testing.TB, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("golden: want a list, got %T", v)
	}
	return l
}
