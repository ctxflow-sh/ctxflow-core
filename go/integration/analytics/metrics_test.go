//go:build integration

package analytics

// The turn and model-call metrics of an environment (getTurnMetrics, getModelCallMetrics) read next to its health.
// The data goes in through OTLP; every expected figure is worked out by hand from the durations, tokens, models and
// days written here.

import (
	"math"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The past days of the fixed data. Units without a start time count on the day they are received, which is later.
var (
	metricDay1 = harness.Day(-311)
	metricDay2 = harness.Day(-310)
	metricDay3 = harness.Day(-309)
)

type metricLatency struct {
	Measured int     `json:"measured"`
	Of       int     `json:"of"`
	MinMs    float64 `json:"minMs"`
	AvgMs    float64 `json:"avgMs"`
	MaxMs    float64 `json:"maxMs"`
	P95Ms    float64 `json:"p95Ms"`
	P99Ms    float64 `json:"p99Ms"`
}

type metricTokens struct {
	Measured int  `json:"measured"`
	Of       int  `json:"of"`
	In       *int `json:"in"`
	Out      *int `json:"out"`
}

type metricWindow struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type turnDay struct {
	Day     string         `json:"day"`
	Turns   int            `json:"turns"`
	Latency *metricLatency `json:"latency"`
}

type turnMetrics struct {
	Window metricWindow `json:"window"`
	Total  struct {
		Turns          int                     `json:"turns"`
		StartedOutside int                     `json:"startedOutside"`
		Latency        figureOf[metricLatency] `json:"latency"`
	} `json:"total"`
	Days []turnDay `json:"days"`
}

type callDay struct {
	Day     string         `json:"day"`
	Calls   int            `json:"calls"`
	Latency *metricLatency `json:"latency"`
	Tokens  *metricTokens  `json:"tokens"`
}

type modelLoad struct {
	Provider *string        `json:"provider"`
	Model    *string        `json:"model"`
	Calls    int            `json:"calls"`
	Latency  *metricLatency `json:"latency"`
	Tokens   *metricTokens  `json:"tokens"`
	Days     []callDay      `json:"days"`
}

type callMetrics struct {
	Window metricWindow `json:"window"`
	Total  struct {
		Calls          figureOf[int]           `json:"calls"`
		StartedOutside int                     `json:"startedOutside"`
		Latency        figureOf[metricLatency] `json:"latency"`
		Tokens         figureOf[metricTokens]  `json:"tokens"`
	} `json:"total"`
	Days       []callDay   `json:"days"`
	Models     []modelLoad `json:"models"`
	MoreModels int         `json:"moreModels"`
}

// latencyOf is the expected latency, in ms, with the averages and percentiles to three decimals.
func latencyOf(measured, of int, low, avg, high, p95, p99 float64) *metricLatency {
	return &metricLatency{Measured: measured, Of: of, MinMs: low, AvgMs: avg, MaxMs: high, P95Ms: p95, P99Ms: p99}
}

// tokensOf is the expected token sums when the calls report both sides.
func tokensOf(measured, of, in, out int) *metricTokens {
	return &metricTokens{Measured: measured, Of: of, In: new(in), Out: new(out)}
}

// round3 rounds the milliseconds of l to three decimals.
func round3(l *metricLatency) *metricLatency {
	if l == nil {
		return nil
	}
	r := func(v float64) float64 { return math.Round(v*1000) / 1000 }
	return latencyOf(l.Measured, l.Of, r(l.MinMs), r(l.AvgMs), r(l.MaxMs), r(l.P95Ms), r(l.P99Ms))
}

// assertSame compares two values by their JSON text, so that a failure shows the figures.
func assertSame(t *testing.T, what string, got, want any) {
	t.Helper()
	harness.Equal(t, what, harness.JSON(t, got), harness.JSON(t, want))
}

// roundCallDays rounds the latency of each day.
func roundCallDays(days []callDay) {
	for i := range days {
		days[i].Latency = round3(days[i].Latency)
	}
}

// assertFigure fails unless the figure has the status; a figure that is not available also gives a reason that holds
// each of the numbers.
func assertFigure(t *testing.T, what string, f anyFigure, status string, numbers ...int) {
	t.Helper()
	harness.Equal(t, what+" status", f.head().Status, status)
	harness.Equal(t, what+" has a value", f.hasValue(), status != "unavailable")
	if status == "available" {
		return
	}
	reason := harness.Deref(t, f.head().Reason, what+" reason")
	if reason == "" {
		t.Errorf("%s: empty reason", what)
	}
	for _, n := range numbers {
		if !regexp.MustCompile(`\b` + strconv.Itoa(n) + `\b`).MatchString(reason) {
			t.Errorf("%s: reason %q does not state %d", what, reason, n)
		}
	}
}

// assertFullWindow fails unless the applied window is the instants of harness.Window.
func assertFullWindow(t *testing.T, got metricWindow) {
	t.Helper()
	harness.AssertTimeText(t, "window from", got.From, time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC))
	harness.AssertTimeText(t, "window to", got.To, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC))
}

type metricsSuite struct{ s *harness.Server }

// account seeds an environment with its owner and sends it the requests of spans, in order.
func (m metricsSuite) account(t *testing.T, label string, requests ...[]harness.OTLPSpan) dataAccount {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	for _, spans := range requests {
		harness.IngestOK(t, m.s, tenant.Secret, harness.RequestBody("metrics-agent", spans...))
	}
	return dataAccount{tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
}

func (m metricsSuite) turns(t *testing.T, a dataAccount, window string) turnMetrics {
	t.Helper()
	got := harness.OK[turnMetrics](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/turns?"+window))
	for i := range got.Days {
		got.Days[i].Latency = round3(got.Days[i].Latency)
	}
	got.Total.Latency.Value = round3(got.Total.Latency.Value)
	return got
}

func (m metricsSuite) calls(t *testing.T, a dataAccount, window string) callMetrics {
	t.Helper()
	got := harness.OK[callMetrics](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/model-calls?"+window))
	got.Total.Latency.Value = round3(got.Total.Latency.Value)
	roundCallDays(got.Days)
	for i := range got.Models {
		got.Models[i].Latency = round3(got.Models[i].Latency)
		roundCallDays(got.Models[i].Days)
	}
	return got
}

// healthSeries is the part of the environment health that the series of turns must agree with.
type healthSeries struct {
	Turns      int `json:"turns"`
	TurnsByDay []struct {
		Day   string `json:"day"`
		Turns int    `json:"turns"`
	} `json:"turnsByDay"`
}

// on is the turns that health gives for the day.
func (h healthSeries) on(day string) int {
	for _, d := range h.TurnsByDay {
		if d.Day == day {
			return d.Turns
		}
	}
	return 0
}

func (m metricsSuite) health(t *testing.T, a dataAccount, window string) healthSeries {
	t.Helper()
	return harness.OK[healthSeries](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/health?"+window))
}

// spanAt is the span of the trace that runs from `from` to `to` ms after the start of the day.
func spanAt(trace, span, parent int, day, name string, from, to int, attrs ...harness.KeyValue) harness.OTLPSpan {
	return harness.NewSpan(harness.SpanOptions{
		Name: name, Trace: trace, Span: span, Parent: parent, At: day + "T00:00:00Z", From: from, To: to, Attributes: attrs,
	})
}

// turnAt is an agent turn, the root (span 1) of its trace.
func agentTurnAt(trace int, day string, from, to int, attrs ...harness.KeyValue) harness.OTLPSpan {
	attrs = append(attrs, harness.Attribute("gen_ai.operation.name", "invoke_agent"),
		harness.Attribute("gen_ai.agent.name", "support"))
	return spanAt(trace, 1, 0, day, "invoke_agent support", from, to, attrs...)
}

// usage is the token attributes of a model span.
func usage(in, out int) []harness.KeyValue {
	return []harness.KeyValue{
		harness.Attribute("gen_ai.usage.input_tokens", in), harness.Attribute("gen_ai.usage.output_tokens", out),
	}
}

// modelAttrs is a GenAI model operation of the provider and model; an empty one is left out.
func modelAttrs(operation, provider, model string, extra ...harness.KeyValue) []harness.KeyValue {
	attrs := []harness.KeyValue{harness.Attribute("gen_ai.operation.name", operation)}
	if provider != "" {
		attrs = append(attrs, harness.Attribute("gen_ai.provider.name", provider))
	}
	if model != "" {
		attrs = append(attrs, harness.Attribute("gen_ai.request.model", model))
	}
	return append(attrs, extra...)
}

// without removes a time of a span.
func without(span harness.OTLPSpan, field string) harness.OTLPSpan {
	delete(span, field)
	return span
}

const (
	startField = "startTimeUnixNano"
	endField   = "endTimeUnixNano"
)

// knownDrafts are first versions of a turn and a model call, with figures that the later versions replace: a span received several
// times counts once, with its latest version.
func knownDrafts() []harness.OTLPSpan {
	return []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 50000),
		spanAt(1, 2, 1, metricDay1, "chat", 0, 9000, modelAttrs("chat", "openai", "draft-model", usage(900, 900)...)...),
	}
}

// knownTurns are nine turns. Day 1: agent turns of 1, 2, 3 and 4 s (the last one starts a second before midnight).
// Day 2: an agent turn of 10 s, a trace with no agent that lasts 7 s, an agent turn with no end and one that ends
// before it starts. Today (received): an agent turn with no start. The agent span alone reports 5000 input tokens.
func knownTurns() []harness.OTLPSpan {
	return []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 1000, usage(5000, 5000)...),
		agentTurnAt(2, metricDay1, 10000, 12000),
		agentTurnAt(3, metricDay1, 20000, 23000),
		agentTurnAt(4, metricDay1, 86399000, 86403000),
		agentTurnAt(5, metricDay2, 36000000, 36010000),
		// No agent: from the earliest start (0) to the latest end (7000) of all its spans, activity or not.
		spanAt(6, 1, 0, metricDay2, "POST /chat", 0, 500, harness.Attribute("http.request.method", "POST")),
		spanAt(6, 3, 1, metricDay2, "render", 2500, 7000),
		without(agentTurnAt(7, metricDay2, 40000000, 40001000), endField),
		agentTurnAt(8, metricDay2, 41000000, 40999000),
		without(agentTurnAt(9, metricDay2, 0, 1000), startField),
	}
}

// knownCalls are sixteen counted model calls (plus two wrappers and an embedding that are not counted).
func knownCalls() []harness.OTLPSpan {
	const h = 3600000
	gpt := func(in, out int) []harness.KeyValue { return modelAttrs("chat", "openai", "gpt-a", usage(in, out)...) }
	claude := func(extra ...harness.KeyValue) []harness.KeyValue {
		return modelAttrs("chat", "anthropic", "claude-x", extra...)
	}
	return []harness.OTLPSpan{
		spanAt(1, 2, 1, metricDay1, "chat", 100, 200, gpt(10, 1)...),
		spanAt(2, 2, 1, metricDay1, "chat", 10100, 10300, modelAttrs("text_completion", "openai", "gpt-a", usage(20, 2)...)...),
		spanAt(3, 2, 1, metricDay1, "chat", 20100, 20400, modelAttrs("generate_content", "openai", "gpt-a", usage(30, 3)...)...),
		spanAt(4, 2, 1, metricDay1, "chat", 86399100, 86399500, gpt(40, 4)...),
		spanAt(1, 3, 1, metricDay1, "chat", 300, 550, modelAttrs("chat", "openai", "", usage(11, 12)...)...),
		spanAt(2, 3, 1, metricDay1, "generate", 10400, 10750,
			harness.Attribute("openinference.span.kind", "LLM"), harness.Attribute("llm.model_name", "local"),
			harness.Attribute("llm.token_count.prompt", 13), harness.Attribute("llm.token_count.completion", 14)),

		spanAt(5, 2, 1, metricDay2, "chat", 10*h, 10*h+1000, gpt(50, 5)...),
		// A wrapper around a call that reports tokens: only the inner one (600 ms, 60/6) counts.
		spanAt(5, 3, 1, metricDay2, "wrapper", 10*h, 10*h+5000, modelAttrs("chat", "openai", "wrapper-model", usage(999, 999)...)...),
		spanAt(5, 4, 3, metricDay2, "chat", 10*h+100, 10*h+700, gpt(60, 6)...),
		// Not a model call.
		spanAt(5, 5, 1, metricDay2, "embeddings", 10*h, 10*h+100, modelAttrs("embeddings", "openai", "embedder", usage(1000, 0)...)...),
		// The same model name under another provider, with input tokens only.
		spanAt(5, 6, 1, metricDay2, "chat", 10*h, 10*h+500,
			modelAttrs("chat", "azure", "gpt-a", harness.Attribute("gen_ai.usage.input_tokens", 7))...),
		// A wrapper whose child reports no tokens: it is counted, and so is the child.
		spanAt(5, 7, 1, metricDay2, "chat", 10*h, 10*h+700, claude(usage(70, 7)...)...),
		spanAt(5, 8, 7, metricDay2, "chat", 10*h, 10*h+650, claude()...),
		// A plain span between two model calls, the outer one still open: only the inner one (900 ms, 6/6) counts.
		spanAt(5, 9, 1, metricDay2, "chat", 10*h, 10*h+800, claude(usage(5, 5)...)...),
		spanAt(5, 10, 9, metricDay2, "chain", 10*h, 10*h+800),
		spanAt(5, 11, 10, metricDay2, "chat", 10*h, 10*h+900, claude(usage(6, 6)...)...),
		spanAt(6, 2, 1, metricDay2, "chat", 1000, 3000, gpt(100, 10)...),
		without(spanAt(7, 2, 1, metricDay2, "chat", 40000000, 40000100, gpt(8, 1)...), endField),
		spanAt(8, 2, 1, metricDay2, "chat", 41000000, 40999000, modelAttrs("chat", "openai", "gpt-a")...),
		without(spanAt(9, 2, 1, metricDay2, "chat", 0, 100, modelAttrs("chat", "openai", "lost")...), startField),
	}
}

func (m metricsSuite) knownAccount(t *testing.T) dataAccount {
	t.Helper()
	return m.account(t, "metrics-known", knownDrafts(), append(knownTurns(), knownCalls()...))
}

// receivedOnOneDay seeds an account and returns it with the UTC date on which all its data was received, the day of the
// units with no start time. When midnight passes while the data is sent, it starts again with a fresh account.
func receivedOnOneDay(seed func() dataAccount) (dataAccount, string) {
	for {
		before := time.Now().UTC().Format(time.DateOnly)
		a := seed()
		if time.Now().UTC().Format(time.DateOnly) == before {
			return a, before
		}
	}
}

func (m metricsSuite) turnFigures(t *testing.T, a dataAccount, today string) {
	got := m.turns(t, a, harness.Window)
	assertFullWindow(t, got.Window)
	harness.Equal(t, "total turns", got.Total.Turns, 9)
	harness.Equal(t, "health turns are the same", m.health(t, a, harness.Window).Turns, 9)
	harness.Equal(t, "turns started outside", got.Total.StartedOutside, 0)
	// Six measured: 1, 2, 3, 4, 7 and 10 s. The percentiles are over all of them, not over the daily ones.
	assertFigure(t, "turn latency", got.Total.Latency, "partial", 6, 9)
	assertSame(t, "total latency", got.Total.Latency.Value, latencyOf(6, 9, 1000, 4500, 10000, 9250, 9850))
	assertSame(t, "days", got.Days, []turnDay{
		{Day: metricDay1, Turns: 4, Latency: latencyOf(4, 4, 1000, 2500, 4000, 3850, 3970)},
		{Day: metricDay2, Turns: 4, Latency: latencyOf(2, 4, 7000, 8500, 10000, 9850, 9970)},
		{Day: today, Turns: 1},
	})
}

func (m metricsSuite) callTotals(t *testing.T, a dataAccount, today string) {
	got := m.calls(t, a, harness.Window)
	assertFullWindow(t, got.Window)
	assertFigure(t, "calls", got.Total.Calls, "available")
	assertSame(t, "calls", got.Total.Calls.Value, 16)
	harness.Equal(t, "calls started outside", got.Total.StartedOutside, 0)
	assertFigure(t, "call latency", got.Total.Latency, "partial", 13, 16)
	assertSame(t, "total latency", got.Total.Latency.Value, latencyOf(13, 16, 100, 611.538, 2000, 1400, 1880))
	assertFigure(t, "tokens", got.Total.Tokens, "partial", 13, 16)
	assertSame(t, "total tokens", got.Total.Tokens.Value, tokensOf(13, 16, 425, 71))
	assertSame(t, "days", got.Days, []callDay{
		{Day: metricDay1, Calls: 6, Latency: latencyOf(6, 6, 100, 266.667, 400, 387.5, 397.5), Tokens: tokensOf(6, 6, 124, 36)},
		{Day: metricDay2, Calls: 9, Latency: latencyOf(7, 9, 500, 907.143, 2000, 1700, 1940), Tokens: tokensOf(7, 9, 301, 35)},
		{Day: today, Calls: 1},
	})
	harness.Equal(t, "moreModels", got.MoreModels, 0)
}

// modelName is "provider/model" of a row, with "-" for a null one.
func modelName(row modelLoad) string {
	name := func(s *string) string {
		if s == nil {
			return "-"
		}
		return *s
	}
	return name(row.Provider) + "/" + name(row.Model)
}

func (m metricsSuite) modelRows(t *testing.T, a dataAccount, today string) {
	got := m.calls(t, a, harness.Window)
	rows, position := map[string]modelLoad{}, map[string]int{}
	for i, row := range got.Models {
		rows[modelName(row)], position[modelName(row)] = row, i
	}
	harness.Equal(t, "rows", len(got.Models), 6)
	// Most calls first, then provider, then model. Where a null sorts is not said, so it is not asserted.
	harness.Equal(t, "first row", position["openai/gpt-a"], 0)
	harness.Equal(t, "second row", position["anthropic/claude-x"], 1)
	if position["azure/gpt-a"] > position["openai/lost"] {
		t.Errorf("azure/gpt-a comes after openai/lost: %v", position)
	}
	row := func(provider, model string, calls int, latency *metricLatency, tokens *metricTokens, days ...callDay) modelLoad {
		out := modelLoad{Calls: calls, Latency: latency, Tokens: tokens, Days: days}
		if provider != "-" {
			out.Provider = new(provider)
		}
		if model != "-" {
			out.Model = new(model)
		}
		return out
	}
	one := func(provider, model, day string, ms float64, in, out int) modelLoad {
		latency, tokens := latencyOf(1, 1, ms, ms, ms, ms, ms), tokensOf(1, 1, in, out)
		return row(provider, model, 1, latency, tokens, callDay{Day: day, Calls: 1, Latency: latency, Tokens: tokens})
	}
	claude, claudeTokens := latencyOf(3, 3, 650, 750, 900, 880, 896), tokensOf(2, 3, 76, 13)
	azure := latencyOf(1, 1, 500, 500, 500, 500, 500)
	azureTokens := &metricTokens{Measured: 1, Of: 1, In: new(7)}
	for _, want := range []modelLoad{
		row("openai", "gpt-a", 9, latencyOf(7, 9, 100, 657.143, 2000, 1700, 1940), tokensOf(8, 9, 318, 32),
			callDay{Day: metricDay1, Calls: 4, Latency: latencyOf(4, 4, 100, 250, 400, 385, 397), Tokens: tokensOf(4, 4, 100, 10)},
			callDay{Day: metricDay2, Calls: 5, Latency: latencyOf(3, 5, 600, 1200, 2000, 1900, 1980), Tokens: tokensOf(4, 5, 218, 22)}),
		row("anthropic", "claude-x", 3, claude, claudeTokens,
			callDay{Day: metricDay2, Calls: 3, Latency: claude, Tokens: claudeTokens}),
		row("azure", "gpt-a", 1, azure, azureTokens, callDay{Day: metricDay2, Calls: 1, Latency: azure, Tokens: azureTokens}),
		one("openai", "-", metricDay1, 250, 11, 12),
		one("-", "local", metricDay1, 350, 13, 14),
		row("openai", "lost", 1, nil, nil, callDay{Day: today, Calls: 1}),
	} {
		assertSame(t, modelName(want), rows[modelName(want)], want)
	}
}

// wrappedCase is one turn, the trace with its label, whose model calls wrap each other in one way, and its tokens.
type wrappedCase struct {
	name    string
	spans   []harness.OTLPSpan
	in, out int
}

// wrappedCases are seven counted calls of 400, 300, 100, 500, 1000, 600 and 700 ms.
func wrappedCases() []wrappedCase {
	at := func(trace, span, parent, from, to int, attrs ...harness.KeyValue) harness.OTLPSpan {
		return spanAt(trace, span, parent, metricDay1, "work", from, to, attrs...)
	}
	llm := func(in, out int) []harness.KeyValue { return modelAttrs("chat", "openai", "gpt-a", usage(in, out)...) }
	turn := func(trace int) harness.OTLPSpan { return agentTurnAt(trace, metricDay1, 0, 2000) }
	return []wrappedCase{
		{"a plain span between, the outer call open: one call", []harness.OTLPSpan{
			turn(1), at(1, 2, 1, 0, 1000, llm(100, 10)...), at(1, 3, 2, 100, 900), at(1, 4, 3, 200, 600, llm(1, 2)...),
		}, 1, 2},
		{"an outer call with no end is open: one call", []harness.OTLPSpan{
			turn(2), without(at(2, 2, 1, 0, 1000, llm(200, 20)...), endField), at(2, 3, 2, 100, 900),
			at(2, 4, 3, 200, 500, llm(3, 4)...),
		}, 3, 4},
		{"the outer call ended before the inner one starts: two", []harness.OTLPSpan{
			turn(3), at(3, 2, 1, 0, 100, llm(10, 1)...), at(3, 3, 2, 50, 500), at(3, 4, 3, 200, 700, llm(20, 2)...),
		}, 30, 3},
		{"a tool between: two", []harness.OTLPSpan{
			turn(4), at(4, 2, 1, 0, 1000, llm(30, 5)...),
			at(4, 3, 2, 100, 900, harness.Attribute("gen_ai.operation.name", "execute_tool"),
				harness.Attribute("gen_ai.tool.name", "lookup")),
			at(4, 4, 3, 200, 800, llm(40, 6)...),
		}, 70, 11},
		{"a direct child needs no time condition: one call", []harness.OTLPSpan{
			turn(5), at(5, 2, 1, 0, 100, llm(500, 50)...), at(5, 3, 2, 200, 900, llm(5, 6)...),
		}, 5, 6},
	}
}

// wrappedCalls reads the wrapped cases in the model calls and, turn by turn, in the turn view.
func (m metricsSuite) wrappedCalls(t *testing.T) {
	cases := wrappedCases()
	var spans []harness.OTLPSpan
	for _, c := range cases {
		spans = append(spans, c.spans...)
	}
	a := m.account(t, "metrics-wrapped", spans)
	got := m.calls(t, a, harness.Window)
	latency, tokens := latencyOf(7, 7, 100, 514.286, 1000, 910, 982), tokensOf(7, 7, 109, 26)
	assertSame(t, "calls", got.Total.Calls.Value, 7)
	assertSame(t, "latency", got.Total.Latency.Value, latency)
	assertSame(t, "tokens", got.Total.Tokens.Value, tokens)
	day := []callDay{{Day: metricDay1, Calls: 7, Latency: latency, Tokens: tokens}}
	assertSame(t, "days", got.Days, day)
	assertSame(t, "models", got.Models, []modelLoad{
		{Provider: new("openai"), Model: new("gpt-a"), Calls: 7, Latency: latency, Tokens: tokens, Days: day},
	})
	for i, c := range cases {
		view := harness.TraceTurns[harness.TurnDetail](t, m.s, a.cred, a.tenant, harness.TraceOf(i+1))
		turn := harness.Only(t, view, c.name)
		assertSame(t, c.name+": turn view tokens", []*int{turn.TokensIn, turn.TokensOut}, []int{c.in, c.out})
	}
}

// nothingMeasured is a turn with no end and a call with neither end nor tokens: a unit that lacks a signal is still counted,
// and a figure no unit carries is unavailable, not zero.
func (m metricsSuite) nothingMeasured(t *testing.T) {
	a := m.account(t, "metrics-unmeasured", []harness.OTLPSpan{
		without(agentTurnAt(1, metricDay1, 0, 1000), endField),
		without(spanAt(1, 2, 1, metricDay1, "chat", 0, 100, modelAttrs("chat", "openai", "gpt-a")...), endField),
	})
	turns := m.turns(t, a, harness.Window)
	harness.Equal(t, "total turns", turns.Total.Turns, 1)
	assertFigure(t, "turn latency", turns.Total.Latency, "unavailable")
	assertSame(t, "turn days", turns.Days, []turnDay{{Day: metricDay1, Turns: 1}})

	calls := m.calls(t, a, harness.Window)
	assertFigure(t, "calls", calls.Total.Calls, "available")
	assertSame(t, "calls", calls.Total.Calls.Value, 1)
	assertFigure(t, "call latency", calls.Total.Latency, "unavailable")
	assertFigure(t, "tokens", calls.Total.Tokens, "unavailable")
	day := []callDay{{Day: metricDay1, Calls: 1}}
	assertSame(t, "call days", calls.Days, day)
	assertSame(t, "models", calls.Models, []modelLoad{{Provider: new("openai"), Model: new("gpt-a"), Calls: 1, Days: day}})
}

// noModelCall is an agent turn whose only model-like span is an embedding, which is not a model call.
func (m metricsSuite) noModelCall(t *testing.T) {
	a := m.account(t, "metrics-no-calls", []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 1000, usage(100, 10)...),
		spanAt(1, 2, 1, metricDay1, "embeddings", 0, 100, modelAttrs("embeddings", "openai", "embedder", usage(9, 0)...)...),
	})
	got := m.calls(t, a, harness.Window)
	assertFigure(t, "calls", got.Total.Calls, "unavailable")
	assertFigure(t, "call latency", got.Total.Latency, "unavailable")
	assertFigure(t, "tokens", got.Total.Tokens, "unavailable")
	if harness.Deref(t, got.Total.Calls.UnlockedBy, "calls unlockedBy") == "" {
		t.Error("calls unlockedBy is empty")
	}
	harness.Equal(t, "days", len(got.Days), 0)
	harness.Equal(t, "models", len(got.Models), 0)
	harness.Equal(t, "moreModels", got.MoreModels, 0)
}

// manyModels is 52 models of one call each: 50 rows, two more, and totals that include all.
func (m metricsSuite) manyModels(t *testing.T) {
	spans := []harness.OTLPSpan{agentTurnAt(1, metricDay1, 0, 1000)}
	for i := range 52 {
		name := "model-" + strconv.Itoa(100+i)
		spans = append(spans, spanAt(1, i+2, 1, metricDay1, "chat", 0, 100, modelAttrs("chat", "openai", name, usage(2, 1)...)...))
	}
	got := m.calls(t, m.account(t, "metrics-many-models", spans), harness.Window)
	assertSame(t, "calls", got.Total.Calls.Value, 52)
	assertSame(t, "tokens", got.Total.Tokens.Value, tokensOf(52, 52, 104, 52))
	harness.Equal(t, "moreModels", got.MoreModels, 2)
	harness.Equal(t, "rows", len(got.Models), 50)
	harness.Equal(t, "first row", modelName(harness.First(t, got.Models, "models")), "openai/model-100")
	harness.Equal(t, "last row", modelName(got.Models[len(got.Models)-1]), "openai/model-149")
}

// receiptCut is an instant between what was received before the call and what is received after it, more than a second
// from both.
func receiptCut() string {
	time.Sleep(1100 * time.Millisecond)
	cut := time.Now().UTC().Format(time.RFC3339Nano)
	time.Sleep(1100 * time.Millisecond)
	return cut
}

// wholeTrace is a trace with no agent whose first span was received before the range: its duration still counts it.
func (m metricsSuite) wholeTrace(t *testing.T) {
	a := m.account(t, "metrics-whole-trace", []harness.OTLPSpan{spanAt(1, 1, 0, metricDay1, "POST /chat", 0, 500)})
	cut := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		spanAt(1, 2, 1, metricDay1, "chat", 1000, 3000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...)))
	got := m.turns(t, a, "from="+cut+"&to=2100-01-01T00:00:00Z")
	harness.Equal(t, "total turns", got.Total.Turns, 1)
	assertSame(t, "latency", got.Total.Latency.Value, latencyOf(1, 1, 3000, 3000, 3000, 3000, 3000))
}

func TestMetricsFigures(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	a, today := receivedOnOneDay(func() dataAccount { return m.knownAccount(t) })
	t.Run("turns: totals, days and latency of known turns", func(t *testing.T) { m.turnFigures(t, a, today) })
	t.Run("model calls: totals and days of known calls", func(t *testing.T) { m.callTotals(t, a, today) })
	t.Run("model calls: a row per provider and model", func(t *testing.T) { m.modelRows(t, a, today) })
	t.Run("a signal that no unit carries is not measured, never zero", m.nothingMeasured)
	t.Run("a wrapped call is counted once, as in the turn view", m.wrappedCalls)
	t.Run("no model call in the range", m.noModelCall)
	t.Run("models past the 50", m.manyModels)
	t.Run("a trace with no agent lasts over all its spans", m.wholeTrace)
}

// seriesData is nine turns and five model calls received now whose starts fall before, inside and after the days of
// the range, yesterday to tomorrow, the turns with and without an agent, plus a trace with no activity, which is no turn.
func seriesData(today time.Time) [][]harness.OTLPSpan {
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format(time.DateOnly) }
	noAgent := func(trace, offset int) []harness.OTLPSpan {
		return []harness.OTLPSpan{
			spanAt(trace, 1, 0, day(offset), "POST /chat", 1000, 3000),
			spanAt(trace, 2, 1, day(offset), "chat", 1500, 2000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...),
		}
	}
	call := func(trace, offset int) harness.OTLPSpan {
		return spanAt(trace, 2, 1, day(offset), "chat", 1100, 1600, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...)
	}
	repeated := noAgent(7, 0)
	spans := []harness.OTLPSpan{
		agentTurnAt(1, day(0), 1000, 2000),
		agentTurnAt(2, day(0), 1000, 2000),
		agentTurnAt(3, day(-1), 1000, 2000),
		agentTurnAt(4, day(-10), 1000, 2000),
		agentTurnAt(5, day(-10), 1000, 2000),
		agentTurnAt(8, day(10), 1000, 2000),
		spanAt(10, 1, 0, day(0), "index build", 1000, 2000),
		call(3, -1),
		call(8, 10),
	}
	spans = append(spans, noAgent(6, -10)...)
	spans = append(spans, noAgent(9, 1)...)
	return [][]harness.OTLPSpan{
		// A first version of turn 2 that starts another day: the latest version decides.
		{agentTurnAt(2, day(-1), 1000, 2000)},
		append(spans, repeated...),
		// The same spans again.
		{agentTurnAt(2, day(0), 1000, 2000), repeated[0], repeated[1]},
	}
}

// seriesAddsUp fails unless the days and the units that started outside add up to the total, and each day has the
// turns that health gives for it.
func (m metricsSuite) seriesAddsUp(t *testing.T, a dataAccount, window string, total, outside int, days []turnDay) {
	t.Helper()
	got := m.turns(t, a, window)
	health := m.health(t, a, window)
	harness.Equal(t, "health turns", health.Turns, total)
	harness.Equal(t, "total turns", got.Total.Turns, total)
	sum := 0
	for i := range got.Days {
		sum += got.Days[i].Turns
		got.Days[i].Latency = nil
	}
	harness.Equal(t, "turns started outside", got.Total.StartedOutside, outside)
	harness.Equal(t, "turns of the days and outside", sum+got.Total.StartedOutside, total)
	for _, d := range days {
		harness.Equal(t, "health turns of "+d.Day, health.on(d.Day), d.Turns)
	}
	assertSame(t, "days", got.Days, days)
}

// callSeriesAddsUp fails unless the days of the total and of the one model hold the calls and add up, with the ones
// that started outside, to the total. The calls that no day lists stay in the latency and the tokens.
func (m metricsSuite) callSeriesAddsUp(t *testing.T, a dataAccount, window string, total, outside int, days []callDay) {
	t.Helper()
	got := m.calls(t, a, window)
	assertSame(t, "calls", got.Total.Calls.Value, total)
	harness.Equal(t, "calls started outside", got.Total.StartedOutside, outside)
	latency, tokens := latencyOf(total, total, 500, 500, 500, 500, 500), tokensOf(total, total, total, total)
	assertSame(t, "latency", got.Total.Latency.Value, latency)
	assertSame(t, "tokens", got.Total.Tokens.Value, tokens)
	assertCallDays(t, "days", got.Days, total-outside, days)
	row := harness.Only(t, got.Models, "models")
	harness.Equal(t, "calls of the model", row.Calls, total)
	assertSame(t, "latency of the model", row.Latency, latency)
	assertSame(t, "tokens of the model", row.Tokens, tokens)
	assertCallDays(t, "days of the model", row.Days, total-outside, days)
}

// assertCallDays compares the days and their calls, without latency and tokens, and the sum of the calls.
func assertCallDays(t *testing.T, what string, got []callDay, total int, want []callDay) {
	t.Helper()
	sum := 0
	for i := range got {
		sum += got[i].Calls
		got[i].Latency, got[i].Tokens = nil, nil
	}
	harness.Equal(t, what+": sum of calls", sum, total)
	assertSame(t, what, got, want)
}

// seriesSuite reads an account that holds the series data.
type seriesSuite struct {
	metricsSuite
	a     dataAccount
	today time.Time
}

func (r seriesSuite) day(offset int) string {
	return r.today.AddDate(0, 0, offset).Format(time.DateOnly)
}

// window is from yesterday (inclusive) to the day after tomorrow (exclusive): its last day is tomorrow.
func (r seriesSuite) window() string {
	return "from=" + r.day(-1) + "T00:00:00Z&to=" + r.day(2) + "T00:00:00Z"
}

// daysAndOutside reads the turns and the model calls over the same range: units that start on a day it does not touch
// are on no day, and stay in the totals.
func (r seriesSuite) daysAndOutside(t *testing.T) {
	var turns []turnDay
	var calls []callDay
	// Yesterday, today and tomorrow.
	for i, want := range []struct{ turns, calls int }{{1, 1}, {3, 1}, {1, 1}} {
		turns = append(turns, turnDay{Day: r.day(i - 1), Turns: want.turns})
		calls = append(calls, callDay{Day: r.day(i - 1), Calls: want.calls})
	}
	r.seriesAddsUp(t, r.a, r.window(), 9, 4, turns)
	// Six agent turns of 1 s and three traces of 2 s, whether a day lists them or not.
	assertSame(t, "turn latency", r.turns(t, r.a, r.window()).Total.Latency.Value,
		latencyOf(9, 9, 1000, 1333.333, 2000, 2000, 2000))
	r.callSeriesAddsUp(t, r.a, r.window(), 5, 2, calls)
}

func (r seriesSuite) emptyRange(t *testing.T) {
	r.seriesAddsUp(t, r.a, "from="+r.day(-20)+"T00:00:00Z&to="+r.day(-15)+"T00:00:00Z", 0, 0, []turnDay{})
}

func TestMetricsTurnSeries(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	r := seriesSuite{metricsSuite: m, a: m.account(t, "metrics-series", seriesData(today)...), today: today}
	t.Run("days and units started outside add up to the totals, each day with the turns of health", r.daysAndOutside)
	t.Run("a range in which nothing was received has no turn and no day", r.emptyRange)
}
