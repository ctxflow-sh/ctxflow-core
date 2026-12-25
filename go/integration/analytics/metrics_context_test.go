//go:build integration

package analytics

// The context figures of an environment (getStaleContextMetrics, getContextMetrics) read next to its health and its
// stale-context metric. The data goes in through OTLP; every expected figure is worked out by hand from the turns,
// calls, items and source versions written here.

import (
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const metricDay3 = "2026-03-12"

type ratioDay struct {
	Day         string `json:"day"`
	Numerator   int    `json:"numerator"`
	Denominator int    `json:"denominator"`
}

type contextFigure struct {
	Total          figureOf[ratioFigure] `json:"total"`
	StartedOutside int                   `json:"startedOutside"`
	Days           []ratioDay            `json:"days"`
	EvaluatedFrom  *string               `json:"evaluatedFrom"`
}

// contextFigures are the figures of the two context reads.
type contextFigures struct {
	Stale            contextFigure `json:"stale"`
	MissingRetrieval contextFigure `json:"missingRetrieval"`
	FailedTools      contextFigure `json:"failedTools"`
	FailedRetrievals contextFigure `json:"failedRetrievals"`
}

func (m metricsSuite) context(t *testing.T, a dataAccount, window string) contextFigures {
	t.Helper()
	read := func(route string) contextFigures {
		return harness.OK[contextFigures](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/"+route+"?"+window))
	}
	got := read("context")
	got.Stale = read("stale-context").Stale
	return got
}

// expected is what a figure must hold besides its status.
type expected struct {
	n, d, outside int
	days          []ratioDay
}

// assertContextFigure fails unless the figure holds the ratio, the days and the units started outside.
func assertContextFigure(t *testing.T, what string, got contextFigure, want expected) {
	t.Helper()
	assertSame(t, what+" total", got.Total.Value, ratioFigure{Numerator: want.n, Denominator: want.d, Ratio: float64(want.n) / float64(want.d)})
	harness.Equal(t, what+" started outside", got.StartedOutside, want.outside)
	assertSame(t, what+" days", got.Days, want.days)
}

// sourceVersions are doc-a, which changes on 2026-03-02, and doc-d, which never does.
func sourceVersions() map[string]any {
	source := func(label int, id, hash, at string) harness.PipelineSpan {
		return harness.PipelineSpan{
			Name: "ingest.parse", Service: "corpus", Trace: 900 + label, Span: 900 + label, At: at,
			SourceID: id, SourceVersion: "v" + strconv.Itoa(label), SourceHash: hash,
		}
	}
	return harness.PipelineBody(
		source(1, "doc-a", hash1, "2026-03-01T08:00:00Z"), source(2, "doc-a", hash2, "2026-03-02T08:00:00Z"),
		source(3, "doc-d", hash1, "2026-03-01T08:00:00Z"))
}

// contextItem is a retrieved item: stale when it served the first version of doc-a, current when that of doc-d, of
// unknown state when it names no source.
type contextItem struct{ chunk, source string }

// retrievalOf is a retrieval tool call of the turn of the trace that returned the items, each with the first hash of its
// source.
func retrievalOf(trace, span int, day string, from int, items ...contextItem) harness.OTLPSpan {
	ids, metadata := make([]string, len(items)), make([]string, len(items))
	for i, item := range items {
		ids[i] = item.chunk
		if item.source != "" {
			metadata[i] = `{"ctxflow.source_id":"` + item.source + `","ctxflow.source_hash":"` + hash1 + `"}`
		}
	}
	return spanAt(trace, span, 1, day, "agent.tool_call", from, from+100,
		harness.Attribute("ctxflow.tool.name", "search"), harness.Attribute("ctxflow.tool.kind", "retrieval"),
		harness.StringList("ctxflow.retrieval.item_ids", ids), harness.StringList("ctxflow.retrieval.item_metadata", metadata))
}

// genericRetrieval is a retrieval call that is no tool call, with no item.
func genericRetrieval(trace, span int, day string, from int) harness.OTLPSpan {
	return spanAt(trace, span, 1, day, "retrieve", from, from+100, harness.Attribute("openinference.span.kind", "RETRIEVER"))
}

// inError sets the status of a span to error.
func inError(span harness.OTLPSpan) harness.OTLPSpan {
	span["status"] = map[string]any{"code": 2}
	return span
}

// supportTurn is a turn of the agent support that starts hour hours into the day.
func supportTurn(trace int, day string, hour int) harness.OTLPSpan {
	return agentTurnAt(trace, day, hour*3600000, hour*3600000+5000)
}

// knownContext is nine turns. Day 1: two with retrievals, one with nothing and one with a tool call only. Day 2: a turn
// with generic retrievals, one with a failed native retrieval and one with nothing. Day 3: one with nothing. Today
// (received): one whose turn and retrieval have no start.
func knownContext() []harness.OTLPSpan {
	const h = 3600000
	a, d := contextItem{"a1", "doc-a"}, contextItem{"d1", "doc-d"}
	return []harness.OTLPSpan{
		supportTurn(1, metricDay1, 8),
		retrievalOf(1, 2, metricDay1, 8*h+1000, a, d, contextItem{chunk: "x1"}),
		genericRetrieval(1, 3, metricDay1, 8*h+2000),
		supportTurn(2, metricDay1, 9),
		retrievalOf(2, 2, metricDay1, 9*h+1000, a, contextItem{"a2", "doc-a"}),
		inError(toolCallAt(2, 3, 1, metricDay1, 9*h+2000, 9*h+2100, "lookup")),
		supportTurn(3, metricDay1, 10),
		supportTurn(4, metricDay1, 11),
		toolCallAt(4, 2, 1, metricDay1, 11*h+1000, 11*h+1100, "lookup"),

		supportTurn(5, metricDay2, 8),
		inError(genericRetrieval(5, 2, metricDay2, 8*h+1000)),
		genericRetrieval(5, 3, metricDay2, 8*h+2000),
		supportTurn(6, metricDay2, 9),
		inError(retrievalOf(6, 2, metricDay2, 9*h+1000, a, d)),
		supportTurn(7, metricDay2, 10),
		supportTurn(8, metricDay3, 8),

		without(supportTurn(9, metricDay1, 0), startField),
		without(retrievalOf(9, 2, metricDay1, 1000, a), startField),
	}
}

// contextAccount holds the source versions and the turns.
func (m metricsSuite) contextAccount(t *testing.T, label string, turns ...harness.OTLPSpan) dataAccount {
	t.Helper()
	a := m.account(t, label)
	harness.IngestOK(t, m.s, a.tenant.Secret, sourceVersions())
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent", turns...))
	return a
}

// contextFiguresByHand reads the known turns.
func (m metricsSuite) contextFiguresByHand(t *testing.T, a dataAccount, today string) {
	got := m.context(t, a, harness.Window)
	// Eight items, two of unknown state: one names no source and the retrieval call of the other has no start.
	assertFigure(t, "stale", got.Stale.Total, "partial", 6, 8)
	assertContextFigure(t, "stale", got.Stale, expected{n: 4, d: 6, days: []ratioDay{{metricDay1, 3, 4}, {metricDay2, 1, 2}}})
	harness.Equal(t, "evaluatedFrom", got.Stale.EvaluatedFrom, (*string)(nil))
	for what, f := range map[string]contextFigure{
		"missing retrieval": got.MissingRetrieval, "failed tools": got.FailedTools, "failed retrievals": got.FailedRetrievals,
	} {
		assertFigure(t, what, f.Total, "available")
	}
	// Turns 3, 7 and 8 have no retrieval and no tool call.
	assertContextFigure(t, "missing retrieval", got.MissingRetrieval, expected{n: 3, d: 9, days: []ratioDay{
		{metricDay1, 1, 4}, {metricDay2, 1, 3}, {metricDay3, 1, 1}, {today, 0, 1},
	}})
	// A native retrieval is a tool call.
	assertContextFigure(t, "failed tools", got.FailedTools, expected{n: 2, d: 6, days: []ratioDay{
		{metricDay1, 1, 4}, {metricDay2, 1, 1}, {today, 0, 1},
	}})
	assertContextFigure(t, "failed retrievals", got.FailedRetrievals, expected{n: 1, d: 3, days: []ratioDay{
		{metricDay1, 0, 1}, {metricDay2, 1, 2},
	}})
}

// onlyNoStartLeftOut is a current item and a stale one whose retrieval call has no start: the second is on no day.
func (m metricsSuite) onlyNoStartLeftOut(t *testing.T) {
	a := m.contextAccount(t, "metrics-context-no-start",
		supportTurn(1, metricDay1, 8), retrievalOf(1, 2, metricDay1, 8*3600000, contextItem{"d1", "doc-d"}),
		without(retrievalOf(1, 3, metricDay1, 0, contextItem{"a1", "doc-a"}), startField))
	got := m.context(t, a, harness.Window).Stale
	assertFigure(t, "stale", got.Total, "partial", 1, 2)
	assertContextFigure(t, "stale", got, expected{n: 0, d: 1, days: []ratioDay{{metricDay1, 0, 1}}})
	harness.Equal(t, "evaluatedFrom", got.EvaluatedFrom, (*string)(nil))
}

// assertNothingToDivide fails unless the figure is unavailable with a reason, and has no day.
func assertNothingToDivide(t *testing.T, what string, f contextFigure) {
	t.Helper()
	assertFigure(t, what, f.Total, "unavailable")
	harness.Equal(t, what+" days and started outside", [2]int{len(f.Days), f.StartedOutside}, [2]int{})
}

// nothingToDivide is a turn with neither retrieval nor tool call, and a range in which nothing was received.
func (m metricsSuite) nothingToDivide(t *testing.T) {
	a := m.contextAccount(t, "metrics-context-nothing", supportTurn(1, metricDay1, 8))
	for _, window := range []string{harness.Window, "from=2020-01-01T00:00:00Z&to=2020-02-01T00:00:00Z"} {
		got := m.context(t, a, window)
		assertNothingToDivide(t, "stale", got.Stale)
		assertNothingToDivide(t, "missing retrieval", got.MissingRetrieval)
		assertNothingToDivide(t, "failed tools", got.FailedTools)
		assertNothingToDivide(t, "failed retrievals", got.FailedRetrievals)
	}
	m.contextAgrees(t, a, harness.Window)
}

// startedOutsideContext reads turns received now whose starts fall before, inside and after the days of the range,
// yesterday to tomorrow: per start, one turn with a failed native and a failed generic retrieval of a stale item, and
// one turn with nothing.
func (m metricsSuite) startedOutsideContext(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format(time.DateOnly) }
	var spans []harness.OTLPSpan
	for i, offset := range []int{-10, -1, 0, 10} {
		trace := 2*i + 1
		spans = append(spans,
			supportTurn(trace, day(offset), 8),
			inError(retrievalOf(trace, 2, day(offset), 8*3600000, contextItem{"a1", "doc-a"})),
			inError(genericRetrieval(trace, 3, day(offset), 8*3600000)),
			supportTurn(trace+1, day(offset), 9))
	}
	got := m.context(t, m.contextAccount(t, "metrics-context-outside", spans...), "from="+day(-1)+"T00:00:00Z&to="+day(2)+"T00:00:00Z")
	days := func(n, d int) []ratioDay { return []ratioDay{{day(-1), n, d}, {day(0), n, d}} }
	all := expected{n: 4, d: 4, outside: 2, days: days(1, 1)}
	assertContextFigure(t, "stale", got.Stale, all)
	assertContextFigure(t, "failed tools", got.FailedTools, all)
	assertContextFigure(t, "failed retrievals", got.FailedRetrievals, all)
	assertContextFigure(t, "missing retrieval", got.MissingRetrieval, expected{n: 4, d: 8, outside: 4, days: days(1, 2)})
}

// figureSaid is what health and the context reads must say alike of a figure.
type figureSaid struct {
	Status string
	Value  *ratioFigure
	Reason *string
}

func saidOf(f figureOf[ratioFigure]) figureSaid { return figureSaid{f.Status, f.Value, f.Reason} }

// contextAgrees fails unless the totals are those of health and, for stale, of the stale-context metric.
func (m metricsSuite) contextAgrees(t *testing.T, a dataAccount, window string) {
	t.Helper()
	got := m.context(t, a, window)
	health := harness.OK[struct {
		Tiles struct {
			MissingRetrieval figureOf[ratioFigure] `json:"missing-retrieval"`
			FailedTools      figureOf[ratioFigure] `json:"failed-tools"`
		} `json:"tiles"`
		FailedRetrievals figureOf[ratioFigure] `json:"failedRetrievals"`
	}](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/health?"+window))
	assertSame(t, "missing retrieval and health", saidOf(got.MissingRetrieval.Total), saidOf(health.Tiles.MissingRetrieval))
	assertSame(t, "failed tools and health", saidOf(got.FailedTools.Total), saidOf(health.Tiles.FailedTools))
	assertSame(t, "failed retrievals and health", saidOf(got.FailedRetrievals.Total), saidOf(health.FailedRetrievals))

	metrics := harness.OK[struct {
		Metrics []staleMetric `json:"metrics"`
	}](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics?"+window))
	metric := harness.Find(t, metrics.Metrics, "metric stale-context", func(s staleMetric) bool { return s.ID == "stale-context" })
	var numerator, denominator *int
	if value := got.Stale.Total.Value; value != nil {
		numerator, denominator = &value.Numerator, &value.Denominator
	}
	assertSame(t, "stale and the stale-context metric",
		[]any{got.Stale.Total.Status, numerator, denominator}, []any{metric.Status, metric.Numerator, metric.Denominator})
}

func TestMetricsContextFigures(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	a, today := receivedOnOneDay(func() dataAccount { return m.contextAccount(t, "metrics-context", knownContext()...) })
	t.Run("totals and days of known turns, calls and items", func(t *testing.T) { m.contextFiguresByHand(t, a, today) })
	t.Run("the totals are those of health and of the stale-context metric", func(t *testing.T) { m.contextAgrees(t, a, harness.Window) })
	t.Run("an item whose retrieval has no start makes the figure partial", m.onlyNoStartLeftOut)
	t.Run("nothing to divide is not measured, as in health", m.nothingToDivide)
	t.Run("units started outside the days of the range", m.startedOutsideContext)
	t.Run("past the newest 20,000 items only the days evaluated in full are listed", m.pastTheItemCap)
}

// staleItems is n retrieved items of doc-a, served with its first version.
func staleItems(prefix string, n int) []contextItem {
	items := make([]contextItem, n)
	for i := range items {
		items[i] = contextItem{prefix + strconv.Itoa(i), "doc-a"}
	}
	return items
}

// itemsTurn is a turn of the agent support, in its own trace, with a retrieval call that returned the items.
func itemsTurn(trace int, day string, items []contextItem) []harness.OTLPSpan {
	return []harness.OTLPSpan{supportTurn(trace, day, 8), retrievalOf(trace, 2, day, 8*3600000, items...)}
}

// assertStaleAtCap reads the stale context of the window over more than 20,000 items or with items left out: 20,000 are
// evaluated, all of them stale, the figure is partial and the days and evaluatedFrom are those given.
func (m metricsSuite) assertStaleAtCap(t *testing.T, a dataAccount, window string, evaluatedFrom *string, days []ratioDay) contextFigure {
	t.Helper()
	got := m.context(t, a, window).Stale
	assertFigure(t, "stale", got.Total, "partial")
	assertContextFigure(t, "stale", got, expected{n: 20000, d: 20000, days: days})
	harness.Equal(t, "evaluatedFrom", harness.TextOr(got.EvaluatedFrom, "null"), harness.TextOr(evaluatedFrom, "null"))
	m.contextAgrees(t, a, window)
	return got
}

// assertReasonNamesCap fails unless the reason of the figure names the limit of 20,000 items.
func assertReasonNamesCap(t *testing.T, f contextFigure) {
	t.Helper()
	reason := harness.Deref(t, f.Total.Reason, "reason")
	if !regexp.MustCompile(`\b20[,. ]?000\b`).MatchString(reason) {
		t.Errorf("reason %q does not name the limit of 20,000 items", reason)
	}
}

// pastTheItemCap grows one environment over the item cap, with stale items whose calls start two days ago, yesterday and
// today. A span holds at most 10,000 list items.
func (m metricsSuite) pastTheItemCap(t *testing.T) {
	start := time.Now()
	today := start.UTC().Truncate(24 * time.Hour)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format(time.DateOnly) }
	// 20,000 dated items and one whose retrieval call has no start: only that one is left out.
	spans := append(itemsTurn(1, day(-2), staleItems("p", 400)), itemsTurn(2, day(0), staleItems("r", 9800))...)
	spans = append(spans, retrievalOf(2, 3, day(0), 8*3600000+200, staleItems("s", 9800)...),
		without(retrievalOf(2, 4, day(0), 0, staleItems("n", 1)...), startField))
	a := m.contextAccount(t, "metrics-context-cap", spans...)
	m.assertStaleAtCap(t, a, harness.Window, nil, []ratioDay{{day(-2), 400, 400}, {day(0), 19600, 19600}})

	// 600 items more, of yesterday: the newest 20,000 are all of today and 400 of yesterday.
	send := func(trace, offset, n int) {
		harness.IngestOK(t, m.s, a.tenant.Secret,
			harness.RequestBody("metrics-agent", itemsTurn(trace, day(offset), staleItems("t"+strconv.Itoa(trace), n))...))
	}
	send(3, -1, 600)
	todayOn := day(0)
	got := m.assertStaleAtCap(t, a, harness.Window, &todayOn, []ratioDay{{todayOn, 19600, 19600}})
	assertReasonNamesCap(t, got)

	// 401 items more, of today: today holds 20,001, so the cut is inside the last day of the range.
	send(4, 0, 401)
	tomorrow := day(1)
	window := "from=1970-01-01T00:00:00Z&to=" + time.Now().UTC().Format(time.RFC3339Nano)
	got = m.assertStaleAtCap(t, a, window, &tomorrow, []ratioDay{})
	assertReasonNamesCap(t, got)
	t.Logf("21,002 items in three cuts: sent and read in %s", time.Since(start))
}
