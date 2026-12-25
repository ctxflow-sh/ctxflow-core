package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Tool is a public operation as a protocol with flat named arguments sees it (the MCP server): its metadata and one
// JSON Schema object whose properties are the path parameters, the query parameters and the fields of the body.
type Tool struct {
	Info        Info
	InputSchema map[string]any
}

// Reply is what an operation answered when it was invoked in process.
type Reply struct {
	Status int
	Body   []byte
}

// toolPlan says where each argument of a tool goes in the request of its operation.
type toolPlan struct {
	tool    Tool
	path    map[string]bool
	query   map[string]bool
	hasBody bool
	oc      *opContext
}

// buildTools derives the tools from the operations that are public and expose themselves to MCP. It runs once, after
// the registry is sealed and the schemas are final.
func (a *API) buildTools() {
	a.tools = map[string]*toolPlan{}
	for _, e := range a.entries {
		if e.info == nil || e.info.Audience != AudiencePublic || e.info.MCP == nil || !e.info.MCP.Expose {
			continue
		}
		a.tools[e.info.ID] = a.planOf(e)
	}
}

// planOf is the tool of an operation: the schema of every parameter and body field as one flat object.
func (a *API) planOf(e *entry) *toolPlan {
	plan := &toolPlan{path: map[string]bool{}, query: map[string]bool{}, oc: e.oc}
	props, required := a.addParams(plan, e.oc.doc.Parameters)
	if rb := e.oc.doc.RequestBody; rb != nil {
		if media := rb.Content["application/json"]; media != nil && media.Schema != nil {
			plan.hasBody = true
			required = append(required, a.addBody(props, media.Schema, rb.Required)...)
		}
	}
	slices.Sort(required)
	plan.tool = Tool{
		Info:        *e.info,
		InputSchema: map[string]any{"type": "object", "properties": props, "required": slices.Compact(required)},
	}
	return plan
}

// addParams adds the path and query parameters to the plan and returns their schemas and the ones to require.
func (a *API) addParams(plan *toolPlan, params []*huma.Param) (map[string]any, []string) {
	props, required := map[string]any{}, []string{}
	for _, p := range params {
		if (p.In != "path" && p.In != "query") || p.Schema == nil {
			continue
		}
		s := a.jsonSchema(p.Schema)
		if _, has := s["description"]; !has && p.Description != "" {
			s["description"] = p.Description
		}
		props[p.Name] = s
		if p.In == "path" {
			plan.path[p.Name] = true
		} else {
			plan.query[p.Name] = true
		}
		if p.In == "path" || p.Required {
			required = append(required, p.Name)
		}
	}
	return props, required
}

// addBody adds the fields of a body to props, keeping a parameter of the same name, and returns the ones to require.
func (a *API) addBody(props map[string]any, body *huma.Schema, required bool) []string {
	fields, names := FlattenObject(a.jsonSchema(body))
	for name, s := range fields {
		if _, taken := props[name]; taken {
			// One flat object cannot tell the two apart; it is a mistake of the declaration, found at boot.
			panic(fmt.Sprintf("api: tool input: the body field %q has the name of a path or query parameter", name))
		}
		props[name] = s
	}
	if !required {
		return nil
	}
	return names
}

// Tools lists the tools, sorted by operation id. It is available after Handler.
func (a *API) Tools() []Tool {
	out := make([]Tool, 0, len(a.tools))
	for _, p := range a.tools {
		out = append(out, p.tool)
	}
	slices.SortFunc(out, func(x, y Tool) int { return strings.Compare(x.Info.ID, y.Info.ID) })
	return out
}

// Invoke runs the operation with this id in process, through the router, as a request of its own that carries the
// Authorization header of outer and nothing else of it: no cookie, so a session can never act through it. The request
// goes through the guard and the input validation of the operation like an HTTP call. args are the flat arguments of the
// tool. An id that is no tool is a 404 envelope.
func (a *API) Invoke(outer *http.Request, id string, args map[string]json.RawMessage) Reply {
	plan := a.tools[id]
	if plan == nil {
		env := newEnvelope(apierr.NotFound, declaredError, "Unknown tool "+id, nil)
		return Reply{Status: env.Status, Body: marshalEnvelope(env)}
	}
	req, env := plan.request(outer, args)
	if env != nil {
		return Reply{Status: env.Status, Body: marshalEnvelope(env)}
	}
	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	a.router.ServeHTTP(rec, req)
	return Reply{Status: rec.status, Body: rec.body.Bytes()}
}

// request builds the request of a tool call, or the VALIDATION envelope of a missing path parameter.
func (p *toolPlan) request(outer *http.Request, args map[string]json.RawMessage) (*http.Request, *envelope) {
	info := p.tool.Info
	target := Prefix + info.Path
	var missing []error
	for name := range p.path {
		text, ok := scalarText(args[name])
		if !ok {
			missing = append(missing, detail("path."+name, "required path argument "+name+" is missing or not a string, number or boolean", nil))
			continue
		}
		target = strings.ReplaceAll(target, "{"+name+"}", url.PathEscape(text))
	}
	if len(missing) > 0 {
		return nil, p.oc.validation(missing)
	}
	query, body := p.split(args)
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader = http.NoBody
	if p.hasBody {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, newEnvelope(apierr.Internal, undeclaredError, "", nil)
		}
		reader = bytes.NewReader(b)
	}
	// The context of the outer request holds the routing state of chi; a router that finds it would route the new
	// request as the outer one, so it is cleared.
	ctx := context.WithValue(guard.WithMCP(outer.Context()), chi.RouteCtxKey, nil)
	req, err := http.NewRequestWithContext(ctx, info.Method, target, reader)
	if err != nil {
		return nil, newEnvelope(apierr.Internal, undeclaredError, "", nil)
	}
	req.RemoteAddr = outer.RemoteAddr
	if h := outer.Header.Get("Authorization"); h != "" {
		req.Header.Set("Authorization", h)
	}
	if p.hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// split sorts the arguments that are not in the path into the query and the body.
func (p *toolPlan) split(args map[string]json.RawMessage) (url.Values, map[string]json.RawMessage) {
	query := url.Values{}
	body := map[string]json.RawMessage{}
	for name, raw := range args {
		switch {
		case p.path[name]:
		case p.query[name]:
			for _, v := range queryValues(raw) {
				query.Add(name, v)
			}
		case p.hasBody:
			body[name] = raw
		}
	}
	return query, body
}

// scalarText is a JSON string, number or boolean as the text of a path or query value.
func scalarText(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return "", false
	}
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	case bool:
		return strconv.FormatBool(t), true
	}
	return "", false
}

// queryValues turns an argument into the values of a query parameter: an array repeats the key, an object is its JSON text,
// and null is no value.
func queryValues(raw json.RawMessage) []string {
	if text, ok := scalarText(raw); ok {
		return []string{text}
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil {
		var out []string
		for _, item := range items {
			out = append(out, queryValues(item)...)
		}
		return out
	}
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	return []string{string(raw)}
}

func marshalEnvelope(env *envelope) []byte {
	var buf bytes.Buffer
	_ = marshalJSON(&buf, env) // an envelope always marshals
	return buf.Bytes()
}

// recorder is the ResponseWriter of an in-process call.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if !r.wrote {
		r.status, r.wrote = status, true
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// jsonSchema is the schema of s as plain JSON with every reference inlined (a tool schema stands alone: it has no
// components). A reference to a schema that is already being inlined (a recursive type) becomes an open schema.
func (a *API) jsonSchema(s *huma.Schema) map[string]any {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(fmt.Sprintf("api: marshal a schema: %v", err))
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		panic(fmt.Sprintf("api: read a schema: %v", err))
	}
	out, _ := InlineRefs(v, a.component).(map[string]any)
	constify(out)
	return out
}

// component is the schema registered under name, as plain JSON.
func (a *API) component(name string) (any, bool) {
	target, found := a.reg.Map()[name]
	if !found {
		return nil, false
	}
	raw, err := json.Marshal(target)
	if err != nil {
		panic(fmt.Sprintf("api: marshal a schema: %v", err))
	}
	var v any
	_ = json.Unmarshal(raw, &v) // a schema that marshaled reads back
	return v, true
}
