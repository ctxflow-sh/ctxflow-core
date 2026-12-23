package harness

import (
	"net/http"
	"testing"
)

// MCPPath is the MCP endpoint (Streamable HTTP, POST only).
const MCPPath = "/api/v1/mcp"

// MCP sends one JSON-RPC call to the MCP endpoint with a Bearer token (a service key or an OAuth access token; none
// when empty) and returns the HTTP answer.
func MCP(t testing.TB, s *Server, token, method string, params any) Resp {
	t.Helper()
	headers := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	body := JSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return Raw(t, s, http.MethodPost, MCPPath, headers, []byte(body))
}

// Tool is a tool of tools/list.
type Tool struct {
	Name        string
	Description string
	InputSchema struct {
		Properties map[string]any
		Required   []string
	}
	Annotations struct{ ReadOnlyHint *bool }
}

// ListTools lists the tools the MCP server offers to the token.
func ListTools(t testing.TB, s *Server, token string) []Tool {
	t.Helper()
	return MCPResult[struct{ Tools []Tool }](t, MCP(t, s, token, "tools/list", map[string]any{})).Tools
}

// ToolNames lists the names of the tools.
func ToolNames(tools []Tool) []string {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return names
}

// ProjectIDs lists the ids of the projects the tool listProjects returns to the token.
func ProjectIDs(t testing.TB, s *Server, token string) []string {
	t.Helper()
	projects := ToolJSON[[]struct{ ID string }](t, CallTool(t, s, token, "listProjects", map[string]any{}))
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	return ids
}

// ToolResult is the result of a tools/call: the text blocks of the answer, and whether it is a tool error.
type ToolResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// MCPResult requires status 200 and decodes the "result" of the JSON-RPC answer into a T.
func MCPResult[T any](t testing.TB, r Resp) T {
	t.Helper()
	return Decode[struct {
		Result T `json:"result"`
	}](t, r.RequireStatus(t, http.StatusOK)).Result
}

// CallTool calls the tool name with args as token and returns the result (a tool error is still a 200).
func CallTool(t testing.TB, s *Server, token, name string, args any) ToolResult {
	t.Helper()
	return MCPResult[ToolResult](t, MCP(t, s, token, "tools/call", map[string]any{"name": name, "arguments": args}))
}

// Text is the text of the first content block; the test fails when there is none.
func (r ToolResult) Text(t testing.TB) string {
	t.Helper()
	return First(t, r.Content, "tool result content").Text
}

// ToolJSON decodes the text of a tool result into a T; the test fails when the result is a tool error.
func ToolJSON[T any](t testing.TB, r ToolResult) T {
	t.Helper()
	if r.IsError {
		t.Fatalf("tool error: %s", r.Text(t))
	}
	var v T
	DecodeJSON(t, r.Text(t), &v)
	return v
}

// ErrorCode is the `code` of the JSON text of a tool error.
func (r ToolResult) ErrorCode(t testing.TB) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	DecodeJSON(t, r.Text(t), &body)
	return body.Code
}
