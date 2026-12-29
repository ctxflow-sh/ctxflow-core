// Package mcp is the MCP server of the core: Streamable HTTP, stateless, at /api/v1/mcp. Its tools are the public
// operations of the contract that declare mcp expose; a tool call runs the operation in process through the router of
// the contract layer with the Authorization header of the request, so the guard of the operation (credential, role,
// project limit) and its input validation apply as for HTTP.
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	gosdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Path is where the server is mounted.
const Path = api.Prefix + "/mcp"

// Config is what the server is built with.
type Config struct {
	// Version is the version of this build, sent to the client as the server version.
	Version string
	// Challenge is the WWW-Authenticate value of a 401 on this path. It names the OAuth document of the protected
	// resource, so an OAuth client knows where to authorize.
	Challenge func(r *http.Request) string
}

// Register mounts the server on a. It is called before a.Handler(): the tools are read from the API on the first
// request, when the registry is sealed.
//
// The endpoint takes `Authorization: Bearer` only; the guard never reads the session cookie. The credentials it
// accepts are the ones guard.Bearer asks the Authenticator for: a service key or a personal token, and whatever the
// Authenticator accepts for a request marked with guard.IsMCP (an OAuth access token). Each tool call checks its own
// operation's guard again.
func Register(a *api.API, cfg Config) {
	tools := sync.OnceValue(a.Tools)
	handler := gosdk.NewStreamableHTTPHandler(func(r *http.Request) *gosdk.Server {
		return newServer(a, cfg.Version, tools(), r)
	}, &gosdk.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// The SDK refuses a request that arrives on a loopback connection with a Host that is not localhost, as a
		// defence against DNS rebinding of a server that trusts the network. This one trusts nothing about the
		// network: every request needs an Authorization bearer, which a browser never adds on its own, and the
		// cookie is never read. A reverse proxy or a tunnel sidecar on the same host reaches it over loopback with
		// the public Host, so the check would refuse real traffic.
		DisableLocalhostProtection: true,
	})
	api.Raw(a, http.MethodPost, Path, guard.Bearer(), func(w http.ResponseWriter, r *http.Request, _ guard.Tenant) {
		handler.ServeHTTP(w, r)
	}, api.Answer405(), api.Challenge(cfg.Challenge))
}

// newServer builds the server of one request: stateless, so there is nothing to keep between requests.
func newServer(a *api.API, version string, tools []api.Tool, r *http.Request) *gosdk.Server {
	server := gosdk.NewServer(&gosdk.Implementation{Name: "ctxflow", Version: version}, &gosdk.ServerOptions{Instructions: instructions})
	known := map[string]bool{}
	for _, t := range tools {
		known[t.Info.ID] = true
		info := t.Info
		server.AddTool(&gosdk.Tool{
			Name:        info.ID,
			Description: describe(info.Summary, info.Description, info.MCP.Description),
			InputSchema: t.InputSchema,
			Annotations: annotations(info),
		}, func(_ context.Context, req *gosdk.CallToolRequest) (*gosdk.CallToolResult, error) {
			return call(a, r, info.ID, req.Params.Arguments), nil
		})
	}
	server.AddReceivingMiddleware(unknownTool(known))
	return server
}

// annotations tell the client what a tool does: a GET only reads; any other method says whether it is destructive,
// which the protocol assumes when it is not said.
func annotations(info api.Info) *gosdk.ToolAnnotations {
	if info.Method == http.MethodGet {
		return &gosdk.ToolAnnotations{ReadOnlyHint: true}
	}
	return &gosdk.ToolAnnotations{DestructiveHint: &info.Destructive}
}

// unknownTool answers a call to a tool the server does not have as a NOT_FOUND tool error, instead of the protocol error the SDK would send.
func unknownTool(known map[string]bool) gosdk.Middleware {
	return func(next gosdk.MethodHandler) gosdk.MethodHandler {
		return func(ctx context.Context, method string, req gosdk.Request) (gosdk.Result, error) {
			if call, ok := req.(*gosdk.CallToolRequest); ok && method == "tools/call" && call.Params != nil && !known[call.Params.Name] {
				return textResult(failureText(toolFailure{Code: string(apierr.NotFound), Message: "Unknown tool " + call.Params.Name}), true), nil
			}
			return next(ctx, method, req)
		}
	}
}

// call runs one tool and returns its result: the output as JSON text, or the error as a tool error, never as a
// protocol error.
func call(a *api.API, r *http.Request, id string, raw json.RawMessage) *gosdk.CallToolResult {
	args := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return textResult(failureText(toolFailure{Code: string(apierr.Validation), Message: "expected object"}), true)
		}
	}
	reply := a.Invoke(r, id, args)
	text, failed := resultText(reply.Status, reply.Body)
	return textResult(text, failed)
}

func textResult(text string, failed bool) *gosdk.CallToolResult {
	return &gosdk.CallToolResult{IsError: failed, Content: []gosdk.Content{&gosdk.TextContent{Text: text}}}
}
