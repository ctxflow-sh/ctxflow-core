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
