//go:build integration

package analytics

// The tool-call and app-call metrics of an environment (getToolCallMetrics, getAppCallMetrics). The data goes in
// through OTLP; every expected figure is worked out by hand from the durations and days written here.

import (
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	toolCallsRoute = "tool-calls"
	appCallsRoute  = "app-calls"
)

type loadDay struct {
	Day     string         `json:"day"`
	Calls   int            `json:"calls"`
	Latency *metricLatency `json:"latency"`
}

// loadGroup is a row of a tool or of a protocol.
type loadGroup struct {
	Tool     string         `json:"tool,omitempty"`
	Protocol string         `json:"protocol,omitempty"`
	Calls    int            `json:"calls"`
	Latency  *metricLatency `json:"latency"`
}

type loadMetrics struct {
	Window metricWindow `json:"window"`
	Total  struct {
		Calls          figureOf[int]           `json:"calls"`
		StartedOutside int                     `json:"startedOutside"`
		Latency        figureOf[metricLatency] `json:"latency"`
	} `json:"total"`
	Days      []loadDay   `json:"days"`
	Tools     []loadGroup `json:"tools"`
	MoreTools int         `json:"moreTools"`
	Protocols []loadGroup `json:"protocols"`
}

func (m metricsSuite) load(t *testing.T, a dataAccount, route, window string) loadMetrics {
	t.Helper()
	got := harness.OK[loadMetrics](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/metrics/"+route+"?"+window))
	got.Total.Latency.Value = round3(got.Total.Latency.Value)
	for i := range got.Days {
		got.Days[i].Latency = round3(got.Days[i].Latency)
	}
	for _, groups := range [][]loadGroup{got.Tools, got.Protocols} {
		for i := range groups {
			groups[i].Latency = round3(groups[i].Latency)
		}
	}
	return got
}

// ofKind sets the OTLP kind of a span: 2 is server, 3 is client.
func ofKind(span harness.OTLPSpan, kind int) harness.OTLPSpan {
	span["kind"] = kind
	return span
}

// toolCallAt is a tool call of an agent; an empty name is left out.
func toolCallAt(trace, span, parent int, day string, from, to int, name string, extra ...harness.KeyValue) harness.OTLPSpan {
	attrs := append([]harness.KeyValue{harness.Attribute("ctxflow.tool.kind", "tool")}, extra...)
	if name != "" {
		attrs = append(attrs, harness.Attribute("ctxflow.tool.name", name))
	}
	return spanAt(trace, span, parent, day, "agent.tool_call", from, to, attrs...)
}

// toolServerAt is the MCP server side of the tool call with the label parent.
func toolServerAt(trace, span, parent int, day string, from, to int, name string, extra ...harness.KeyValue) harness.OTLPSpan {
	return ofKind(toolCallAt(trace, span, parent, day, from, to, name, extra...), 2)
}

// plainRetrievalAt is a retrieval with no tool.
func plainRetrievalAt(trace, span, parent int, day string, from, to int) harness.OTLPSpan {
	return spanAt(trace, span, parent, day, "retrieve", from, to,
		harness.Attribute("openinference.span.kind", "RETRIEVER"),
		harness.Attribute("retrieval.documents.0.document.id", "chunk-1"))
}

// namedRetrievalAt is a retrieval tool with a name of its own: it is a tool call.
func namedRetrievalAt(trace, span, parent int, day string, from, to int, name string) harness.OTLPSpan {
	return spanAt(trace, span, parent, day, "agent.tool_call", from, to,
		harness.Attribute("ctxflow.tool.kind", "retrieval"), harness.Attribute("ctxflow.tool.name", name),
		harness.StringList("ctxflow.retrieval.item_ids", []string{"chunk-1"}))
}

func callID(id string) harness.KeyValue { return harness.Attribute("gen_ai.tool.call.id", id) }

// knownDays are the days of the known calls: nine on day 1, three on day 2 of which one is measured (it lasts
// secondMs), and one today.
func knownDays(first *metricLatency, secondMs float64, today string) []loadDay {
	second := latencyOf(1, 3, secondMs, secondMs, secondMs, secondMs, secondMs)
	return []loadDay{
		{Day: metricDay1, Calls: first.Of, Latency: first},
		{Day: metricDay2, Calls: second.Of, Latency: second},
		{Day: today, Calls: 1},
	}
}

// knownToolCalls are thirteen tool calls. Day 1: nine, one of them a second before midnight, two of them a client and
// server pair. Day 2: one of 2 s, one with no end and one that ends before it starts. Today (received): one with no
// start. The plain retrieval and the model call are no tool calls.
func knownToolCalls() []harness.OTLPSpan {
	return []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 10000),
		toolCallAt(1, 2, 1, metricDay1, 0, 100, "search"),
		toolCallAt(1, 3, 1, metricDay1, 0, 200, "search"),
		toolCallAt(1, 4, 1, metricDay1, 0, 300, "search"),
		toolCallAt(1, 5, 1, metricDay1, 0, 400, "search"),
		// A pair lasts from its earliest start (900) to its latest end (2100).
		toolCallAt(1, 6, 1, metricDay1, 1000, 1500, "lookup", callID("pair-1")),
		toolServerAt(1, 7, 6, metricDay1, 900, 2100, "lookup", callID("pair-1")),
		// The client names no tool: the known name of the server is the name of the pair. 600 ms.
		toolCallAt(1, 8, 1, metricDay1, 3000, 3600, "", callID("pair-2")),
		toolServerAt(1, 9, 8, metricDay1, 3100, 3500, "lookup", callID("pair-2")),
		namedRetrievalAt(1, 10, 1, metricDay1, 0, 500, "kb_search"),
		toolCallAt(1, 11, 1, metricDay1, 0, 700, ""),
		plainRetrievalAt(1, 12, 1, metricDay1, 0, 9000),
		spanAt(1, 13, 1, metricDay1, "chat", 0, 9000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...),
		agentTurnAt(2, metricDay1, 86398000, 86401000),
		toolCallAt(2, 2, 1, metricDay1, 86399900, 86400700, "search"),

		agentTurnAt(3, metricDay2, 0, 10000),
		toolCallAt(3, 2, 1, metricDay2, 1000, 3000, "search"),
		without(toolCallAt(3, 3, 1, metricDay2, 1000, 1100, "lookup"), endField),
		toolCallAt(3, 4, 1, metricDay2, 5000, 4000, "lookup"),
		without(toolCallAt(3, 5, 1, metricDay2, 0, 100, "search"), startField),
	}
}

// toolFigures reads the known tool calls. A first version of one call, with another name and duration, was sent before
// the rest: a re-sent span counts once, with its latest version.
func (m metricsSuite) toolFigures(t *testing.T) {
	a, today := receivedOnOneDay(func() dataAccount {
		return m.account(t, "metrics-tools",
			[]harness.OTLPSpan{toolCallAt(1, 2, 1, metricDay2, 0, 50000, "draft_tool")}, knownToolCalls())
	})
	got := m.load(t, a, toolCallsRoute, harness.Window)
	assertFullWindow(t, got.Window)
	assertFigure(t, "calls", got.Total.Calls, "available")
	assertSame(t, "calls", got.Total.Calls.Value, 13)
	harness.Equal(t, "started outside", got.Total.StartedOutside, 0)
	// Measured: 100 to 800 ms in steps of 100, 1200 and 2000 ms.
	assertFigure(t, "latency", got.Total.Latency, "partial", 10, 13)
	assertSame(t, "latency", got.Total.Latency.Value, latencyOf(10, 13, 100, 680, 2000, 1640, 1928))
	assertSame(t, "days", got.Days, knownDays(latencyOf(9, 9, 100, 533.333, 1200, 1040, 1168), 2000, today))
	// Most calls first, then name.
	assertSame(t, "tools", got.Tools, []loadGroup{
		{Tool: "search", Calls: 7, Latency: latencyOf(6, 7, 100, 633.333, 2000, 1700, 1940)},
		{Tool: "lookup", Calls: 4, Latency: latencyOf(2, 4, 600, 900, 1200, 1170, 1194)},
		{Tool: "kb_search", Calls: 1, Latency: latencyOf(1, 1, 500, 500, 500, 500, 500)},
		{Tool: unnamedTool, Calls: 1, Latency: latencyOf(1, 1, 700, 700, 700, 700, 700)},
	})
	harness.Equal(t, "moreTools", got.MoreTools, 0)
}

// manyTools is 52 tools of one call each: 50 rows, two more, and totals that include all.
func (m metricsSuite) manyTools(t *testing.T) {
	spans := []harness.OTLPSpan{agentTurnAt(1, metricDay1, 0, 1000)}
	for i := range 52 {
		spans = append(spans, toolCallAt(1, i+2, 1, metricDay1, 0, 100, "tool-"+strconv.Itoa(100+i)))
	}
	got := m.load(t, m.account(t, "metrics-many-tools", spans), toolCallsRoute, harness.Window)
	assertSame(t, "calls", got.Total.Calls.Value, 52)
	assertSame(t, "latency", got.Total.Latency.Value, latencyOf(52, 52, 100, 100, 100, 100, 100))
	harness.Equal(t, "moreTools", got.MoreTools, 2)
	harness.Equal(t, "rows", len(got.Tools), 50)
	harness.Equal(t, "first row", harness.First(t, got.Tools, "tools").Tool, "tool-100")
	harness.Equal(t, "last row", got.Tools[len(got.Tools)-1].Tool, "tool-149")
}

// httpAt is an HTTP call of the kind.
func httpAt(trace, span, parent int, day string, from, to, kind int) harness.OTLPSpan {
	return ofKind(spanAt(trace, span, parent, day, "GET", from, to,
		harness.Attribute("http.request.method", "GET"), harness.Attribute("server.address", "api.example.com"),
		harness.Attribute("url.template", "/orders/{id}")), kind)
}

// dbAt is a database call.
func dbAt(trace, span, parent int, day string, from, to int) harness.OTLPSpan {
	return ofKind(spanAt(trace, span, parent, day, "SELECT orders", from, to,
		harness.Attribute("db.system.name", "postgresql"), harness.Attribute("db.operation.name", "SELECT"),
		harness.Attribute("db.collection.name", "orders")), 3)
}

// mcpAt is a side of an MCP request: the two sides of one have the same id.
func mcpAt(trace, span, parent, from, to, kind int, method, id string) harness.OTLPSpan {
	return ofKind(spanAt(trace, span, parent, metricDay1, method, from, to, harness.Attribute("mcp.method.name", method),
		harness.Attribute("mcp.session.id", "session-1"), harness.Attribute("jsonrpc.request.id", id)), kind)
}

// executeTool is a GenAI tool call.
func executeTool(trace, span, parent int, day string, from, to int) harness.OTLPSpan {
	return spanAt(trace, span, parent, day, "execute_tool search", from, to,
		harness.Attribute("gen_ai.operation.name", "execute_tool"), harness.Attribute("gen_ai.tool.name", "search"),
		callID("wrapped-1"))
}

// knownAppCalls are twelve app calls, and the spans that are not one: incoming HTTP requests (kind server), the server
// side of a pair, the HTTP requests that carry a model call or an MCP call, the MCP protocol messages and a tool call
// over MCP.
func knownAppCalls() []harness.OTLPSpan {
	const client, server = 3, 2
	pipeline := harness.StepSpan(harness.StepOptions{
		Name: "load", Trace: 3, Span: 1, At: metricDay1 + "T00:00:00Z", To: 5000,
		Pipeline: &harness.Pipeline{ID: "run-1", Name: "orders"},
	})
	return []harness.OTLPSpan{
		// Day 1, HTTP: a job with no agent (100 ms), a call of a turn (300) and a pair (400). An incoming request is no
		// call: one alone (200 ms) and one that is the root over an agent span (9 s).
		httpAt(1, 1, 0, metricDay1, 0, 100, client),
		agentTurnAt(2, metricDay1, 0, 10000),
		httpAt(2, 2, 1, metricDay1, 0, 300, client),
		httpAt(2, 3, 1, metricDay1, 1000, 1400, client),
		httpAt(2, 4, 3, metricDay1, 1100, 1300, server),
		httpAt(4, 1, 0, metricDay1, 0, 200, server),
		httpAt(12, 1, 0, metricDay1, 0, 9000, server),
		spanAt(12, 2, 1, metricDay1, "invoke_agent support", 100, 8900,
			harness.Attribute("gen_ai.operation.name", "invoke_agent"), harness.Attribute("gen_ai.agent.name", "support")),
		// Day 1, database: under a tool (10 ms), in a pipeline step (20) and alone (30).
		toolCallAt(2, 5, 1, metricDay1, 2000, 2500, "orders"),
		dbAt(2, 6, 5, metricDay1, 2100, 2110),
		pipeline,
		dbAt(3, 2, 1, metricDay1, 0, 20),
		dbAt(5, 1, 0, metricDay1, 0, 30),
		// Day 1, MCP: a resource read seen on both sides (500 ms) and a prompt seen by the server only (60).
		mcpAt(2, 7, 1, 3000, 3500, client, "resources/read", "1"),
		mcpAt(2, 8, 7, 3100, 3400, server, "resources/read", "1"),
		// A server span with no client span is a call: here without a session id.
		ofKind(spanAt(6, 1, 0, metricDay1, "prompts/get", 0, 60,
			harness.Attribute("mcp.method.name", "prompts/get"), harness.Attribute("jsonrpc.request.id", "2")), server),

		// Transport: the HTTP request of a model call and the one of an MCP client call.
		spanAt(2, 9, 1, metricDay1, "chat", 4000, 5000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...),
		httpAt(2, 10, 9, metricDay1, 4100, 4900, client),
		httpAt(2, 11, 7, metricDay1, 3050, 3450, client),
		// Protocol messages, in a turn and alone.
		mcpAt(2, 12, 1, 100, 200, client, "tools/list", "3"),
		mcpAt(2, 13, 12, 110, 190, server, "tools/list", "3"),
		mcpAt(7, 1, 0, 0, 700, client, "initialize", "4"),
		// A tool call over MCP: the three spans are the one tool call.
		executeTool(2, 14, 1, metricDay1, 6000, 7000),
		mcpAt(2, 15, 14, 6100, 6900, client, "tools/call", "5"),
		mcpAt(2, 16, 15, 6200, 6800, server, "tools/call", "5"),

		// Day 2: a database call of 1 s, one that ends before it starts and an HTTP call with no end. Today: no start.
		dbAt(8, 1, 0, metricDay2, 0, 1000),
		dbAt(9, 1, 0, metricDay2, 5000, 4000),
		without(httpAt(10, 1, 0, metricDay2, 0, 100, client), endField),
		without(httpAt(11, 1, 0, metricDay2, 0, 100, client), startField),
	}
}

// appFigures reads the known app calls; a first version of one call was sent before the rest.
func (m metricsSuite) appFigures(t *testing.T) {
	a, today := receivedOnOneDay(func() dataAccount {
		return m.account(t, "metrics-app-calls",
			[]harness.OTLPSpan{httpAt(1, 1, 0, metricDay2, 0, 50000, 3)}, knownAppCalls())
	})
	got := m.load(t, a, appCallsRoute, harness.Window)
	assertFullWindow(t, got.Window)
	assertFigure(t, "calls", got.Total.Calls, "available")
	assertSame(t, "calls", got.Total.Calls.Value, 12)
	harness.Equal(t, "started outside", got.Total.StartedOutside, 0)
	// Measured: 10, 20, 30, 60, 100, 300, 400, 500 and 1000 ms.
	assertFigure(t, "latency", got.Total.Latency, "partial", 9, 12)
	assertSame(t, "latency", got.Total.Latency.Value, latencyOf(9, 12, 10, 268.889, 1000, 800, 960))
	assertSame(t, "days", got.Days, knownDays(latencyOf(8, 8, 10, 177.5, 500, 465, 493), 1000, today))
	// Most calls first, then protocol.
	assertSame(t, "protocols", got.Protocols, []loadGroup{
		{Protocol: "db", Calls: 5, Latency: latencyOf(4, 5, 10, 265, 1000, 854.5, 970.9)},
		{Protocol: "http", Calls: 5, Latency: latencyOf(3, 5, 100, 266.667, 400, 390, 398)},
		{Protocol: "mcp", Calls: 2, Latency: latencyOf(2, 2, 60, 280, 500, 478, 495.6)},
	})
}

// earlierTransport is a model call received before the range whose HTTP request is received in it: the parent is still
// recognised, and the request is no call.
func (m metricsSuite) earlierTransport(t *testing.T) {
	a := m.account(t, "metrics-earlier-transport", []harness.OTLPSpan{
		spanAt(1, 1, 0, metricDay1, "chat", 0, 1000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...),
	})
	cut := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		httpAt(1, 2, 1, metricDay1, 100, 900, 3), dbAt(2, 1, 0, metricDay1, 0, 40)))
	got := m.load(t, a, appCallsRoute, "from="+cut+"&to=2100-01-01T00:00:00Z")
	assertSame(t, "calls", got.Total.Calls.Value, 1)
	assertSame(t, "protocols", got.Protocols, []loadGroup{
		{Protocol: "db", Calls: 1, Latency: latencyOf(1, 1, 40, 40, 40, 40, 40)},
	})
}

// onlyCall is the group of a protocol with one call of the duration.
func onlyCall(protocol string, ms float64) loadGroup {
	return loadGroup{Protocol: protocol, Calls: 1, Latency: latencyOf(1, 1, ms, ms, ms, ms, ms)}
}

// pairingCase is one trace or more of an environment and the app calls it holds, per protocol.
type pairingCase struct {
	name  string
	spans []harness.OTLPSpan
	want  []loadGroup
}

// pairingCases say which server spans are the server half of a pair, and which HTTP spans are a transport.
func pairingCases() []pairingCase {
	const client, server = 3, 2
	return []pairingCase{
		{"a server span with a session id and a request id and no client span is a call", []harness.OTLPSpan{
			mcpAt(1, 1, 0, 0, 70, server, "resources/read", "1"),
		}, []loadGroup{onlyCall("mcp", 70)}},
		{"a client and a server with one pair id are one call, the client not the direct parent", []harness.OTLPSpan{
			mcpAt(1, 1, 0, 0, 500, client, "resources/read", "1"),
			spanAt(1, 2, 1, metricDay1, "dispatch", 50, 450),
			mcpAt(1, 3, 2, 100, 400, server, "resources/read", "1"),
		}, []loadGroup{onlyCall("mcp", 500)}},
		{"the HTTP request of a tool call to a named server is its transport", []harness.OTLPSpan{
			agentTurnAt(1, metricDay1, 0, 5000),
			// A client tool call to an MCP server, named by the address the client reports.
			ofKind(toolCallAt(1, 2, 1, metricDay1, 0, 1000, "search", harness.Attribute("mcp.method.name", "tools/call"),
				harness.Attribute("server.address", "search.example.com")), client),
			httpAt(1, 3, 2, metricDay1, 100, 900, client),
			// A tool with no server is no transport parent: its request is a call.
			toolCallAt(1, 4, 1, metricDay1, 2000, 3000, "orders"),
			httpAt(1, 5, 4, metricDay1, 2100, 2200, client),
		}, []loadGroup{onlyCall("http", 100)}},
		{"a server span under a client call of another protocol is a call", []harness.OTLPSpan{
			dbAt(1, 1, 0, metricDay1, 0, 300),
			mcpAt(1, 2, 1, 100, 200, server, "resources/read", "1"),
		}, []loadGroup{onlyCall("db", 300), onlyCall("mcp", 100)}},
		{"an incoming HTTP request is no call, under a client call or not", []harness.OTLPSpan{
			dbAt(1, 1, 0, metricDay1, 0, 300),
			httpAt(1, 2, 1, metricDay1, 100, 200, server),
			httpAt(2, 1, 0, metricDay1, 0, 900, server),
		}, []loadGroup{onlyCall("db", 300)}},
		{"an MCP server span under an HTTP client call is a call", []harness.OTLPSpan{
			httpAt(1, 1, 0, metricDay1, 0, 300, client),
			mcpAt(1, 2, 1, 100, 200, server, "resources/read", "1"),
		}, []loadGroup{onlyCall("http", 300), onlyCall("mcp", 100)}},
	}
}

// assertAppCalls fails unless the app calls of the window are one of each wanted protocol.
func (m metricsSuite) assertAppCalls(t *testing.T, a dataAccount, window string, want []loadGroup) {
	t.Helper()
	got := m.load(t, a, appCallsRoute, window)
	assertSame(t, "calls", got.Total.Calls.Value, len(want))
	assertSame(t, "protocols", got.Protocols, want)
}

func (m metricsSuite) pairing(t *testing.T) {
	for _, c := range pairingCases() {
		t.Run(c.name, func(t *testing.T) {
			m.assertAppCalls(t, m.account(t, "metrics-pairing", c.spans), harness.Window, c.want)
		})
	}
}

// lateTransport is an HTTP request whose model call is received after the range: the parent is still recognised.
func (m metricsSuite) lateTransport(t *testing.T) {
	a := m.account(t, "metrics-late-transport",
		[]harness.OTLPSpan{httpAt(1, 2, 1, metricDay1, 100, 900, 3), dbAt(2, 1, 0, metricDay1, 0, 40)})
	cut := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		spanAt(1, 1, 0, metricDay1, "chat", 0, 1000, modelAttrs("chat", "openai", "gpt-a", usage(1, 1)...)...)))
	m.assertAppCalls(t, a, "from=1970-01-01T00:00:00Z&to="+cut, []loadGroup{onlyCall("db", 40)})
}

// earlierClient is the client sides of an HTTP and an MCP pair received before the range and their server sides
// received in it: the clients are still recognised, and the server sides are no calls.
func (m metricsSuite) earlierClient(t *testing.T) {
	a := m.account(t, "metrics-earlier-client", []harness.OTLPSpan{
		httpAt(1, 1, 0, metricDay1, 0, 500, 3), mcpAt(2, 1, 0, 0, 500, 3, "resources/read", "1"),
	})
	cut := receiptCut()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent",
		httpAt(1, 2, 1, metricDay1, 100, 400, 2), mcpAt(2, 2, 1, 100, 400, 2, "resources/read", "1"),
		dbAt(3, 1, 0, metricDay1, 0, 40)))
	m.assertAppCalls(t, a, "from="+cut+"&to=2100-01-01T00:00:00Z", []loadGroup{onlyCall("db", 40)})
}

// assertNoCall fails unless the read has no call: unavailable figures, never a zero, and no day or group.
func assertNoCall(t *testing.T, got loadMetrics) {
	t.Helper()
	assertFigure(t, "calls", got.Total.Calls, "unavailable")
	assertFigure(t, "latency", got.Total.Latency, "unavailable")
	harness.Equal(t, "started outside", got.Total.StartedOutside, 0)
	harness.Equal(t, "days, tools, more tools and protocols",
		[4]int{len(got.Days), len(got.Tools), got.MoreTools, len(got.Protocols)}, [4]int{})
}

// noCalls reads an environment that received a turn with a plain retrieval and an incoming HTTP request, so no tool
// span and no app call, and a range in which nothing was received.
func (m metricsSuite) noCalls(t *testing.T) {
	a := m.account(t, "metrics-no-tool-calls", []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 1000), plainRetrievalAt(1, 2, 1, metricDay1, 0, 100),
		httpAt(2, 1, 0, metricDay1, 0, 100, 2),
	})
	for _, route := range []string{toolCallsRoute, appCallsRoute} {
		for _, window := range []string{harness.Window, "from=2020-01-01T00:00:00Z&to=2020-02-01T00:00:00Z"} {
			assertNoCall(t, m.load(t, a, route, window))
		}
	}
	got := m.load(t, a, toolCallsRoute, harness.Window)
	if harness.Deref(t, got.Total.Calls.UnlockedBy, "calls unlockedBy") == "" {
		t.Error("calls unlockedBy is empty")
	}
}

// nothingTimed is a tool call and a database call with no end: they are counted, and their latency is not measured.
func (m metricsSuite) nothingTimed(t *testing.T) {
	a := m.account(t, "metrics-untimed-calls", []harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 1000),
		without(toolCallAt(1, 2, 1, metricDay1, 0, 100, "search"), endField),
		without(dbAt(2, 1, 0, metricDay1, 0, 100), endField),
	})
	for route, group := range map[string]loadGroup{
		toolCallsRoute: {Tool: "search", Calls: 1}, appCallsRoute: {Protocol: "db", Calls: 1},
	} {
		got := m.load(t, a, route, harness.Window)
		assertFigure(t, route+" calls", got.Total.Calls, "available")
		assertSame(t, route+" calls", got.Total.Calls.Value, 1)
		assertFigure(t, route+" latency", got.Total.Latency, "unavailable")
		assertSame(t, route+" days", got.Days, []loadDay{{Day: metricDay1, Calls: 1}})
		assertSame(t, route+" groups", append(got.Tools, got.Protocols...), []loadGroup{group})
	}
}

// callsOutsideDays reads calls received now whose starts fall before, inside and after the days of the range,
// yesterday to tomorrow. A call that starts on a day the range does not touch is in the total and its group, on no
// day. One call is sent first with another start day: the latest version decides.
func (m metricsSuite) callsOutsideDays(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := func(offset int) string { return today.AddDate(0, 0, offset).Format(time.DateOnly) }
	var spans []harness.OTLPSpan
	for i, offset := range []int{-10, -1, 0, 0, 1, 10} {
		spans = append(spans,
			toolCallAt(i+1, 1, 0, day(offset), 1000, 2000, "search"), dbAt(i+11, 1, 0, day(offset), 1000, 2000))
	}
	a := m.account(t, "metrics-calls-outside",
		[]harness.OTLPSpan{toolCallAt(3, 1, 0, day(-10), 1000, 2000, "search"), dbAt(13, 1, 0, day(-10), 1000, 2000)}, spans)
	latency := latencyOf(6, 6, 1000, 1000, 1000, 1000, 1000)
	for route, group := range map[string]loadGroup{
		toolCallsRoute: {Tool: "search", Calls: 6, Latency: latency},
		appCallsRoute:  {Protocol: "db", Calls: 6, Latency: latency},
	} {
		got := m.load(t, a, route, "from="+day(-1)+"T00:00:00Z&to="+day(2)+"T00:00:00Z")
		assertSame(t, route+" calls", got.Total.Calls.Value, 6)
		harness.Equal(t, route+" started outside", got.Total.StartedOutside, 2)
		assertSame(t, route+" latency", got.Total.Latency.Value, latency)
		for i := range got.Days {
			got.Days[i].Latency = nil
		}
		assertSame(t, route+" days", got.Days, []loadDay{{Day: day(-1), Calls: 1}, {Day: day(0), Calls: 2}, {Day: day(1), Calls: 1}})
		assertSame(t, route+" groups", append(got.Tools, got.Protocols...), []loadGroup{group})
	}
}

func TestMetricsCallFigures(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	t.Run("tool calls: totals, days, percentiles and tools of known calls", m.toolFigures)
	t.Run("tool calls: tools past the 50", m.manyTools)
	t.Run("app calls: what is counted, and totals, days and protocols", m.appFigures)
	t.Run("app calls: the transport of a parent received before the range", m.earlierTransport)
	t.Run("app calls: the transport of a parent received after the range", m.lateTransport)
	t.Run("app calls: a client received before the range", m.earlierClient)
	t.Run("app calls: server halves and transports", m.pairing)
	t.Run("no tool span or app call is unavailable, never zero", m.noCalls)
	t.Run("calls with no duration are counted and not measured", m.nothingTimed)
	t.Run("calls started outside the days of the range", m.callsOutsideDays)
}

// failedToolCalls is the denominator of the health tile failed-tools over the window.
func (m metricsSuite) failedToolCalls(t *testing.T, a dataAccount, window string) int {
	t.Helper()
	health := harness.OK[struct {
		Tiles struct {
			FailedTools figureOf[ratioFigure] `json:"failed-tools"`
		} `json:"tiles"`
	}](t, harness.Get(t, m.s, a.cred, a.tenant.API()+"/health?"+window))
	return harness.Deref(t, health.Tiles.FailedTools.Value, "failed-tools").Denominator
}

// toolCallsAgree fails unless the metrics, the health and the tools page give the calls, per tool, over the window.
func (m metricsSuite) toolCallsAgree(t *testing.T, a dataAccount, window string, want map[string]int) {
	t.Helper()
	total := 0
	for _, calls := range want {
		total += calls
	}
	got := m.load(t, a, toolCallsRoute, window)
	assertSame(t, "calls", got.Total.Calls.Value, total)
	harness.Equal(t, "failed-tools denominator", m.failedToolCalls(t, a, window), total)
	metrics, page := map[string]int{}, map[string]int{}
	for _, row := range got.Tools {
		metrics[row.Tool] = row.Calls
	}
	for _, row := range readActions[toolStatsPage](t, m.s, a.cred, a.tenant, "/tools", window).Items {
		page[row.ToolName] = row.Calls
	}
	assertSame(t, "calls per tool", metrics, want)
	assertSame(t, "calls per tool of the tools page", page, want)
}

// TestMetricsToolCallsAgree: the tool calls are the ones of the failed-tools tile and of the tools page.
func TestMetricsToolCallsAgree(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	pair := []harness.OTLPSpan{
		toolCallAt(1, 2, 1, metricDay1, 100, 900, "lookup", callID("pair-1")),
		toolServerAt(1, 3, 2, metricDay1, 200, 800, "lookup", callID("pair-1")),
	}
	a := m.account(t, "metrics-tools-agree", append([]harness.OTLPSpan{
		agentTurnAt(1, metricDay1, 0, 5000),
		toolCallAt(1, 4, 1, metricDay1, 1000, 1100, "search"),
		toolCallAt(1, 5, 1, metricDay1, 2000, 2100, "search"),
		namedRetrievalAt(1, 6, 1, metricDay1, 0, 500, "kb_search"),
		plainRetrievalAt(1, 7, 1, metricDay1, 0, 500),
		toolCallAt(1, 8, 1, metricDay1, 0, 700, ""),
		executeTool(1, 9, 1, metricDay1, 3000, 4000),
		mcpAt(1, 10, 9, 3100, 3900, 3, "tools/call", "5"),
		mcpAt(1, 11, 10, 3200, 3800, 2, "tools/call", "5"),
	}, pair...), pair)
	// The tools page takes at most 30 days.
	now := time.Now().UTC()
	window := "from=" + now.Add(-24*time.Hour).Format(time.RFC3339) + "&to=" + now.Add(24*time.Hour).Format(time.RFC3339)
	t.Run("with a client and server pair received twice", func(t *testing.T) {
		m.toolCallsAgree(t, a, window, map[string]int{"lookup": 1, "search": 3, "kb_search": 1, unnamedTool: 1})
	})
}
