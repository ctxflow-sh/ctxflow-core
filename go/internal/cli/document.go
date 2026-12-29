package cli

import (
	"bytes"
	_ "embed" // the public document of the API is part of the binary
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
)

// publicDocument is the OpenAPI document of the public operations (`ctxflow openapi --public`), written by
// `pnpm api:generate`. The commands are built from it when the program starts.
//
//go:embed openapi.public.json
var publicDocument []byte

// document is the part of an OpenAPI document that the commands are built from.
type document struct {
	Servers []struct {
		URL string `json:"url"`
	} `json:"servers"`
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]any `json:"schemas"`
	} `json:"components"`
}

type operation struct {
	ID          string      `json:"operationId"`
	Tags        []string    `json:"tags"`
	Summary     string      `json:"summary"`
	Description string      `json:"description"`
	Parameters  []parameter `json:"parameters"`
	RequestBody *struct {
		Required bool `json:"required"`
		Content  map[string]struct {
			Schema any `json:"schema"`
		} `json:"content"`
	} `json:"requestBody"`
	Guard       string     `json:"x-guard"`
	Destructive bool       `json:"x-destructive"`
	TextFields  []string   `json:"x-cli-fields"`
	TextLayout  api.Layout `json:"x-cli-layout"`
}

type parameter struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	Explode     *bool  `json:"explode"`
	Schema      any    `json:"schema"`
}

// endpoint is one operation as the command line sees it.
type endpoint struct {
	group, name, tag     string
	method, path         string
	summary, description string
	needsToken           bool
	// destructive is set for a command that asks before it runs, and text is how its answer is read by a person.
	destructive bool
	text        api.TextOutput
	fields      []field
	body        *body
}

// queries are the query parameters the endpoint takes.
func (e endpoint) queries() map[string]bool {
	out := map[string]bool{}
	for _, f := range e.fields {
		if f.in == inQuery {
			out[f.name] = true
		}
	}
	return out
}

// body says what the request body of an operation takes.
type body struct {
	required bool
	// object is true when the body is a JSON object, whose fields are flags.
	object bool
}

var methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// decodeJSON reads data into v, keeping numbers as they are written.
func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// load reads the document into the base path of the API and its endpoints, sorted by group and name. It fails when two
// operations get the same command, when a group takes the name of a reserved command, or when two inputs of one
// operation get the same flag: a command or an input must never hide another.
func load(data []byte, reserved []string) (string, []endpoint, error) {
	var doc document
	if err := decodeJSON(data, &doc); err != nil {
		return "", nil, fmt.Errorf("read the API document: %w", err)
	}
	if len(doc.Servers) == 0 {
		return "", nil, errors.New("the API document names no server")
	}
	lookup := func(name string) (any, bool) {
		s, ok := doc.Components.Schemas[name]
		return s, ok
	}
	endpoints, problems := endpointsOf(doc, lookup)
	slices.SortStableFunc(endpoints, func(a, b endpoint) int { return strings.Compare(a.command(), b.command()) })
	problems = append(problems, collisions(endpoints, reserved)...)
	return doc.Servers[0].URL, endpoints, errors.Join(problems...)
}

// endpointsOf reads every operation of the document, and says why one cannot be a command.
func endpointsOf(doc document, lookup func(string) (any, bool)) ([]endpoint, []error) {
	var out []endpoint
	var problems []error
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		for _, method := range methods {
			raw, ok := doc.Paths[path][strings.ToLower(method)]
			if !ok {
				continue
			}
			e, err := newEndpoint(method, path, raw, lookup)
			if err != nil {
				problems = append(problems, fmt.Errorf("%s %s: %w", method, path, err))
				continue
			}
			out = append(out, e)
		}
	}
	return out, problems
}

// collisions lists the endpoints whose command is taken: by another endpoint, or by a reserved name as its group.
func collisions(endpoints []endpoint, reserved []string) []error {
	var problems []error
	taken := map[string]endpoint{}
	for _, e := range endpoints {
		if slices.Contains(reserved, e.group) {
			problems = append(problems, fmt.Errorf("%s %s: the group %q is the name of another command", e.method, e.path, e.group))
		}
		if other, found := taken[e.command()]; found {
			problems = append(problems, fmt.Errorf("%s %s and %s %s are both the command %q",
				other.method, other.path, e.method, e.path, e.command()))
		}
		taken[e.command()] = e
	}
	return problems
}

// command is what the user types for the endpoint: its group and name.
func (e endpoint) command() string { return e.group + " " + e.name }

func newEndpoint(method, path string, raw json.RawMessage, lookup func(string) (any, bool)) (endpoint, error) {
	var op operation
	if err := decodeJSON(raw, &op); err != nil {
		return endpoint{}, err
	}
	if op.ID == "" || len(op.Tags) == 0 {
		return endpoint{}, errors.New("the operation needs an operationId and a tag")
	}
	e := endpoint{
		group: groupName(op.Tags[0]), name: commandName(op.Tags[0], op.ID), tag: op.Tags[0],
		method: method, path: path, summary: op.Summary, description: op.Description,
		needsToken: op.Guard != "none", destructive: op.Destructive,
		text: api.TextOutput{Fields: op.TextFields, Layout: op.TextLayout},
	}
	for _, p := range op.Parameters {
		if p.In != "path" && p.In != "query" {
			continue
		}
		f := newField(p.Name, place(p.In), api.InlineRefs(p.Schema, lookup), p.Description)
		f.required = p.Required || p.In == "path"
		f.explode = p.Explode == nil || *p.Explode
		e.fields = append(e.fields, f)
	}
	if rb := op.RequestBody; rb != nil {
		e.body = &body{required: rb.Required}
		e.addBodyFields(api.InlineRefs(rb.Content["application/json"].Schema, lookup))
	}
	return e, e.check()
}

// addBodyFields adds a field per top-level property of an object body.
func (e *endpoint) addBodyFields(schema any) {
	object, ok := schema.(map[string]any)
	if !ok {
		return
	}
	props, required := api.FlattenObject(object)
	e.body.object = len(props) > 0 || object["type"] == "object"
	for _, name := range slices.Sorted(maps.Keys(props)) {
		f := newField(name, inBody, props[name], "")
		f.required = e.body.required && slices.Contains(required, name)
		e.fields = append(e.fields, f)
	}
}

// check fails when a flag would hide another one or a path has a segment no parameter fills.
func (e *endpoint) check() error {
	flags := map[string]bool{"help": true, flagToken: true, flagAPIURL: true, flagTimeout: true, flagJSON: true, flagNoRetry: true}
	if paged(e.queries()) {
		flags[flagAll] = true
	}
	if e.body != nil {
		flags[flagData] = true
	}
	if e.destructive {
		flags[flagYes] = true
	}
	path := e.path
	for _, f := range e.fields {
		if flags[f.flag] {
			return fmt.Errorf("two inputs are the flag --%s", f.flag)
		}
		flags[f.flag] = true
		if f.in == inPath {
			path = strings.ReplaceAll(path, "{"+f.name+"}", "")
		}
	}
	if strings.Contains(path, "{") {
		return errors.New("a path parameter is not declared")
	}
	return nil
}
