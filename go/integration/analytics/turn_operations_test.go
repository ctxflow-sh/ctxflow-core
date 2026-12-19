//go:build integration

package analytics

import (
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// unnamedTool is the name a tool call with no name is shown as.
const unnamedTool = "unknown"

func TestTurnOperations(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("shows the HTTP POST, DB UPDATE and MCP resources/read calls under their tool with the read/write mark, and an unnamed tool as unknown",
		func(t *testing.T) { turnOperations(t, s) })
}

func turnOperations(t *testing.T, s *harness.Server) {
	tenant := harness.SeedTenant(t, "turn-operations")
	cred := harness.OwnerCredential(t, tenant)
	trace := "55555555555555555555555555555555"
	identity := []harness.KeyValue{harness.Attribute("session.id", "s-ops"), harness.Attribute("user.id", "ops-user")}
	// op is a span of the scenario; from and to are ms after 08:00:00.
	op := func(id, parent, name string, kind, from, to int, attrs ...harness.KeyValue) harness.OTLPSpan {
		return harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: id, ParentSpanID: parent, Name: name, Kind: kind,
			Start: harness.Nano("08:00:00", from), End: harness.Nano("08:00:00", to), Attributes: attrs,
		})
	}
	with := func(attrs ...harness.KeyValue) []harness.KeyValue { return append(slices.Clone(identity), attrs...) }
	const turn, tool, post, update, read, unnamed = "5a00000000000001", "5a00000000000002", "5a00000000000003", "5a00000000000004", "5a00000000000005", "5a00000000000006"
	harness.IngestOK(t, s, tenant.Secret, map[string]any{"resourceSpans": []any{
		harness.ResourceGroup("ops-agent", "ctxflow-otel", []harness.OTLPSpan{
			op(turn, "", "agent.turn", 1, -1000, 3000, identity...),
			op(tool, turn, "agent.tool_call", 1, 0, 1000, with(harness.Attribute("ctxflow.tool.name", "update_order"), harness.Attribute("ctxflow.tool.kind", "tool"))...),
			// C-B: an HTTP POST client call of the tool.
			op(post, tool, "POST", 3, 100, 220, harness.Attribute("http.request.method", "POST"), harness.Attribute("url.template", "/customers/{id}"),
				harness.Attribute("server.address", "api.example.com"), harness.Attribute("http.response.status_code", 201)),
			// C-D: a database UPDATE of the tool.
			op(update, tool, "UPDATE client.orders", 3, 300, 340, harness.Attribute("db.system.name", "postgresql"),
				harness.Attribute("db.operation.name", "UPDATE"), harness.Attribute("db.collection.name", "client.orders")),
			// The tool with no name.
			op(unnamed, turn, "agent.tool_call", 1, 1500, 1600, with(harness.Attribute("ctxflow.tool.kind", "tool"))...),
		}),
		// C-G: an MCP server span, no resource uri.
		harness.ResourceGroup("files-mcp", "mcp-server", []harness.OTLPSpan{op(read, tool, "resources/read", 2, 500, 520, harness.Attribute("mcp.method.name", "resources/read"))}),
	}})
	detail := harness.TurnOf(t, s, cred, tenant, onlyTurnRef(t, tenant))
	tools := map[string]harness.ToolCall{}
	var names []string
	for _, c := range detail.ToolCalls {
		tools[c.ToolName] = c
		names = append(names, c.ToolName)
	}
	slices.Sort(names)
	harness.Equal(t, "tools", names, []string{unnamedTool, "update_order"})
	ops := tools["update_order"].Activity.Operations
	var methods []string
	for _, o := range ops {
		methods = append(methods, o.Method)
	}
	harness.Equal(t, "methods", methods, []string{"POST", "UPDATE", "resources/read"})
	if len(ops) != 3 {
		t.Fatalf("update_order has %d operations, want 3", len(ops))
	}
	assertHTTPPost(t, ops[0])
	assertDBUpdate(t, ops[1])
	assertMCPRead(t, ops[2])
	// The tool did write: its own mark follows its calls.
	harness.Equal(t, "access of update_order", tools["update_order"].Access, "write")
	// The tool with no name is a tool call, "unknown", with no operations of its own.
	harness.Equal(t, "operations of the unnamed tool", len(tools[unnamedTool].Activity.Operations), 0)
}

func assertHTTPPost(t *testing.T, o harness.OperationView) {
	t.Helper()
	harness.Equal(t, "post", [11]any{
		o.Protocol, o.Method, harness.TextOr(o.Target, "null"), harness.TextOr(o.TargetTemplate, "null"), o.TemplateDerived,
		harness.TextOr(o.Host, "null"), harness.Deref(t, o.StatusCode, "statusCode"), harness.TextOr(o.Status, "null"), o.Access, o.AccessBasis,
		harness.Deref(t, o.DurationMs, "durationMs"),
	},
		[11]any{"http", "POST", "/customers/{id}", "/customers/{id}", false, "api.example.com", 201, "ok", "write", "method", 120.0})
}

func assertDBUpdate(t *testing.T, o harness.OperationView) {
	t.Helper()
	harness.Equal(t, "update", [5]string{o.Protocol, harness.TextOr(o.System, "null"), o.Method, harness.TextOr(o.Target, "null"), o.Access},
		[5]string{"db", "postgresql", "UPDATE", "client.orders", "write"})
}

func assertMCPRead(t *testing.T, o harness.OperationView) {
	t.Helper()
	harness.Equal(t, "read", [6]any{o.Protocol, o.Method, o.Sides, harness.TextOr(o.ServerName, "null"), o.Target, o.Access},
		[6]any{"mcp", "resources/read", []string{"server"}, "files-mcp", (*string)(nil), "read"})
}
