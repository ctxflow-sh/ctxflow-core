//go:build integration

package httpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The contract of the public document: every parameter and top-level body property is described, and it declares how
// each operation is authenticated.

// The parts of an OpenAPI document that the contract speaks about.
type (
	publicDocument struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas         map[string]publicSchema               `json:"schemas"`
			Parameters      map[string]publicParameter            `json:"parameters"`
			SecuritySchemes map[string]map[string]json.RawMessage `json:"securitySchemes"`
		} `json:"components"`
	}
	publicOperation struct {
		ID         string            `json:"operationId"`
		Guard      string            `json:"x-guard"`
		Security   json.RawMessage   `json:"security"`
		Parameters []publicParameter `json:"parameters"`
		Body       struct {
			Content map[string]struct {
				Schema publicSchema `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
	}
	publicParameter struct {
		Ref         string `json:"$ref"`
		Name        string `json:"name"`
		In          string `json:"in"`
		Description string `json:"description"`
	}
	publicSchema struct {
		Ref         string                  `json:"$ref"`
		Description string                  `json:"description"`
		Properties  map[string]publicSchema `json:"properties"`
		AllOf       []publicSchema          `json:"allOf"`
		AnyOf       []publicSchema          `json:"anyOf"`
		OneOf       []publicSchema          `json:"oneOf"`
	}
)

// servedPublicDocument is GET /api/v1/openapi.json with its operations. It fails on a document without operations.
func (f *httpSuite) servedPublicDocument(t *testing.T) (publicDocument, []publicOperation) {
	t.Helper()
	res := harness.Raw(t, f.s, http.MethodGet, "/api/v1/openapi.json", nil, nil).RequireStatus(t, http.StatusOK)
	var doc publicDocument
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		t.Fatalf("served document: %v", err)
	}
	var operations []publicOperation
	for _, path := range slices.Sorted(maps.Keys(doc.Paths)) {
		operations = append(operations, publicOperations(t, doc.Paths[path])...)
	}
	if len(operations) == 0 {
		t.Fatal("the served document has no operation")
	}
	return doc, operations
}

// publicOperations reads the operations of one path item; each also takes the parameters of the path item.
func publicOperations(t *testing.T, item map[string]json.RawMessage) []publicOperation {
	t.Helper()
	var shared []publicParameter
	if raw, ok := item["parameters"]; ok {
		if err := json.Unmarshal(raw, &shared); err != nil {
			t.Fatalf("parameters of a path item: %v %s", err, raw)
		}
	}
	var operations []publicOperation
	for _, method := range []string{"get", "put", "post", "delete", "patch", "head", "options", "trace"} {
		raw, ok := item[method]
		if !ok {
			continue
		}
		var op publicOperation
		if err := json.Unmarshal(raw, &op); err != nil || op.ID == "" {
			t.Fatalf("served operation without an operationId: %v %s", err, raw)
		}
		op.Parameters = append(op.Parameters, shared...)
		operations = append(operations, op)
	}
	return operations
}

// refName is the component name of a local $ref.
func refName(ref string) string { return ref[strings.LastIndex(ref, "/")+1:] }

// describedSchema reports whether a description is reachable from a property: on it, on the schema its $ref points to,
// or on a member of its composition.
func (d publicDocument) describedSchema(s publicSchema) bool {
	if strings.TrimSpace(s.Description) != "" {
		return true
	}
	if s.Ref != "" {
		return d.describedSchema(d.Components.Schemas[refName(s.Ref)])
	}
	return slices.ContainsFunc(slices.Concat(s.AllOf, s.AnyOf, s.OneOf), d.describedSchema)
}

// bodyProperties maps every top-level property of a body schema, through $ref and composition, to whether it is
// described. `$schema` is not a property of the request.
func (d publicDocument) bodyProperties(s publicSchema, found map[string]bool) {
	if s.Ref != "" {
		d.bodyProperties(d.Components.Schemas[refName(s.Ref)], found)
	}
	for name, property := range s.Properties {
		if name != "$schema" {
			found[name] = found[name] || d.describedSchema(property)
		}
	}
	for _, member := range slices.Concat(s.AllOf, s.AnyOf, s.OneOf) {
		d.bodyProperties(member, found)
	}
}

// reportOffenders fails with every offender at once. A check that looked at nothing fails too.
func reportOffenders(t *testing.T, what string, checked int, offenders []string) {
	t.Helper()
	if checked == 0 {
		t.Fatalf("no %s was checked", what)
	}
	if len(offenders) > 0 {
		slices.Sort(offenders)
		t.Errorf("%d of %d %s have no description:\n%s", len(offenders), checked, what, strings.Join(offenders, "\n"))
	}
}

func (f *httpSuite) parametersDescribed(t *testing.T) {
	doc, operations := f.servedPublicDocument(t)
	var offenders []string
	checked := 0
	for _, op := range operations {
		for _, p := range op.Parameters {
			if p.Ref != "" {
				p = doc.Components.Parameters[refName(p.Ref)]
			}
			if p.In != "path" && p.In != "query" {
				continue
			}
			checked++
			if strings.TrimSpace(p.Description) == "" {
				offenders = append(offenders, fmt.Sprintf("%s: %s parameter %q", op.ID, p.In, p.Name))
			}
		}
	}
	reportOffenders(t, "path and query parameters", checked, offenders)
}

func (f *httpSuite) bodyPropertiesDescribed(t *testing.T) {
	doc, operations := f.servedPublicDocument(t)
	var offenders []string
	checked := 0
	for _, op := range operations {
		for contentType, content := range op.Body.Content {
			if !strings.Contains(contentType, "json") {
				continue
			}
			found := map[string]bool{}
			doc.bodyProperties(content.Schema, found)
			checked += len(found)
			for name, described := range found {
				if !described {
					offenders = append(offenders, fmt.Sprintf("%s: body property %q", op.ID, name))
				}
			}
		}
	}
	reportOffenders(t, "top-level body properties", checked, offenders)
}

func (f *httpSuite) bearerScheme(t *testing.T) {
	doc, _ := f.servedPublicDocument(t)
	scheme, ok := doc.Components.SecuritySchemes["bearer"]
	if !ok {
		t.Fatal("components.securitySchemes.bearer is missing")
	}
	harness.Equal(t, "members of the bearer scheme", slices.Sorted(maps.Keys(scheme)), []string{"description", "scheme", "type"})
	harness.Equal(t, "type", string(scheme["type"]), `"http"`)
	harness.Equal(t, "scheme", string(scheme["scheme"]), `"bearer"`)
	var description string
	if err := json.Unmarshal(scheme["description"], &description); err != nil || strings.TrimSpace(description) == "" {
		t.Errorf("the bearer scheme has no description: %s", scheme["description"])
	}
}

// The two values the `security` of an operation may have, compacted.
const (
	openOperation    = `[]`
	guardedOperation = `[{"bearer":[]}]`
)

// compactSecurity is the security of an operation without spaces, or "absent".
func compactSecurity(raw json.RawMessage) string {
	var out bytes.Buffer
	if json.Compact(&out, raw) != nil {
		return "absent"
	}
	return out.String()
}

func (f *httpSuite) securityByGuard(t *testing.T) {
	_, operations := f.servedPublicDocument(t)
	var offenders []string
	for _, op := range operations {
		want := guardedOperation
		if op.Guard == "none" {
			want = openOperation
		}
		if got := compactSecurity(op.Security); op.Guard == "" || got != want {
			offenders = append(offenders, fmt.Sprintf("%s (x-guard %q): security %s, want %s", op.ID, op.Guard, got, want))
		}
	}
	if len(offenders) > 0 {
		slices.Sort(offenders)
		t.Errorf("%d of %d operations have the wrong security:\n%s", len(offenders), len(operations), strings.Join(offenders, "\n"))
	}
}

// pinnedSecurity pins operations by hand, so that a wrong x-guard cannot agree with a wrong security.
func (f *httpSuite) pinnedSecurity(t *testing.T) {
	_, operations := f.servedPublicDocument(t)
	for id, want := range map[string]string{"getHealth": openOperation, "getIngestHealth": openOperation, "listProjects": guardedOperation} {
		op := harness.Find(t, operations, "operation "+id, func(o publicOperation) bool { return o.ID == id })
		harness.Equal(t, "security of "+id, compactSecurity(op.Security), want)
	}
}
