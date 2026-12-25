package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// View selects which operations a document lists.
type View string

// The views of the OpenAPI document.
const (
	// ViewInternal lists every operation.
	ViewInternal View = "internal"
	// ViewPublic lists the operations with audience public and status done.
	ViewPublic View = "public"
)

// docs holds what the document needs besides huma's own registry.
type docs struct {
	errorSchemas map[apierr.Code]*huma.Schema
	undefined    bool
	built        map[View][]byte
}

// extensions are the x-* keys of an operation, derived from its typed metadata and guard.
func extensions[P any](op Operation, g guard.Guard[P]) map[string]any {
	ext := map[string]any{
		"x-audience": string(op.Audience),
		"x-status":   string(op.Status),
		"x-guard":    string(g.Kind()),
	}
	if op.Scope != "" {
		ext["x-scope"] = string(op.Scope)
	}
	if perms := g.Permissions(); perms != nil {
		ext["x-permission"] = perms
	}
	if op.MCP != nil {
		ext["x-mcp-expose"] = op.MCP.Expose
		if op.MCP.Description != "" {
			ext["x-mcp-description"] = op.MCP.Description
		}
	}
	if op.LargeRead {
		ext["x-large-read"] = true
	}
	if op.Destructive {
		ext["x-destructive"] = true
	}
	if len(op.Text.Fields) > 0 {
		ext["x-cli-fields"] = op.Text.Fields
	}
	if op.Text.Layout != "" {
		ext["x-cli-layout"] = string(op.Text.Layout)
	}
	return ext
}

func infoOf[P any](op Operation, g guard.Guard[P], declared map[apierr.Code]bool) Info {
	return Info{
		ID: op.ID, Method: op.Method, Path: op.Path, Tags: slices.Clone(op.Tags),
		Summary: op.Summary, Description: op.Description,
		Audience: op.Audience, Status: op.Status, Scope: op.Scope, MCP: op.MCP, LargeRead: op.LargeRead, Destructive: op.Destructive,
		Guard: string(g.Kind()), Permissions: g.Permissions(), Errors: sortedCodes(declared),
	}
}

func sortedCodes(set map[apierr.Code]bool) []apierr.Code {
	out := make([]apierr.Code, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// operationOf returns the operation huma put in the document for op.
func (a *API) operationOf(op Operation) *huma.Operation {
	item := a.huma.OpenAPI().Paths[op.Path]
	if item == nil {
		panic(fmt.Sprintf("api: operation %q is not in the document", op.ID))
	}
	var doc *huma.Operation
	switch op.Method {
	case http.MethodGet:
		doc = item.Get
	case http.MethodPost:
		doc = item.Post
	case http.MethodPut:
		doc = item.Put
	case http.MethodPatch:
		doc = item.Patch
	case http.MethodDelete:
		doc = item.Delete
	}
	if doc == nil || doc.OperationID != op.ID {
		panic(fmt.Sprintf("api: operation %q is not in the document", op.ID))
	}
	return doc
}

func hasInput(doc *huma.Operation) bool {
	return len(doc.Parameters) > 0 || doc.RequestBody != nil
}

// documentErrors replaces the error responses huma adds on its own (422, default) with the ones
// of the contract: one response per status, a oneOf of the defined errors of that status and the
// undefined one. It also writes x-errors.
func (a *API) documentErrors(doc *huma.Operation, declared map[apierr.Code]bool) {
	for status := range doc.Responses {
		if n, err := strconv.Atoi(status); err != nil || n >= http.StatusBadRequest {
			delete(doc.Responses, status)
		}
	}
	byStatus := map[int][]apierr.Code{}
	for _, c := range sortedCodes(declared) {
		byStatus[apierr.Status(c)] = append(byStatus[apierr.Status(c)], c)
	}
	for status, codes := range byStatus {
		oneOf := make([]*huma.Schema, 0, len(codes)+1)
		for _, c := range codes {
			oneOf = append(oneOf, a.errorRef(c))
		}
		oneOf = append(oneOf, a.undefinedRef())
		text := strconv.Itoa(status)
		doc.Responses[text] = &huma.Response{
			Description: text,
			Content:     map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{OneOf: oneOf}}},
		}
	}
	if doc.Extensions == nil {
		doc.Extensions = map[string]any{}
	}
	doc.Extensions["x-errors"] = sortedCodes(declared)
}

// documentUndefined lists the statuses of the undefined errors a wire operation answers; a status that already has a
// response (a defined error) is kept.
func (a *API) documentUndefined(doc *huma.Operation, statuses []int) {
	for _, status := range statuses {
		text := strconv.Itoa(status)
		if _, ok := doc.Responses[text]; ok {
			continue
		}
		doc.Responses[text] = &huma.Response{
			Description: text,
			Content:     map[string]*huma.MediaType{"application/json": {Schema: a.undefinedRef()}},
		}
	}
}

const errorSuffix = "Error"

// errorRef is the reference to the component of a defined error; it is created on first use.
func (a *API) errorRef(c apierr.Code) *huma.Schema {
	name := pascal(string(c)) + errorSuffix
	if _, ok := a.docs.errorSchemas[c]; !ok {
		if a.docs.errorSchemas == nil {
			a.docs.errorSchemas = map[apierr.Code]*huma.Schema{}
		}
		props := map[string]*huma.Schema{
			"defined": {Type: "boolean", Const: true},
			"code":    {Type: "string", Const: string(c)},
			"status":  {Type: "integer", Const: apierr.Status(c)},
			"message": {Type: "string", Default: apierr.DefaultMessage(c)},
		}
		required := []string{"defined", "code", "status", "message"}
		if dt := apierr.DataType(c); dt != nil {
			props["data"] = a.reg.Schema(dt, true, "")
			required = append(required, "data")
		}
		a.addComponent(name, &huma.Schema{Type: "object", Properties: props, Required: required})
		a.docs.errorSchemas[c] = &huma.Schema{Ref: "#/components/schemas/" + name}
	}
	return a.docs.errorSchemas[c]
}

// undefinedRef is the reference to the component of an error the operation did not declare.
func (a *API) undefinedRef() *huma.Schema {
	const name = "UndefinedError"
	if !a.docs.undefined {
		a.addComponent(name, &huma.Schema{
			Type: "object",
			Properties: map[string]*huma.Schema{
				"defined": {Type: "boolean", Const: false},
				"code":    {Type: "string"},
				"status":  {Type: "integer"},
				"message": {Type: "string"},
				"data":    {},
			},
			Required: []string{"defined", "code", "status", "message"},
		})
		a.docs.undefined = true
	}
	return &huma.Schema{Ref: "#/components/schemas/" + name}
}

func (a *API) addComponent(name string, s *huma.Schema) {
	if _, taken := a.reg.Map()[name]; taken {
		panic(fmt.Sprintf("api: schema name %q is used by a Go type and by the error envelope", name))
	}
	a.reg.Map()[name] = s
}

// pascal turns UPPER_SNAKE into UpperSnake.
func pascal(s string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(strings.ToLower(s), "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

// schemaName names the schema of a Go type: the type name, prefixed with its package when the
// type is declared in a domain module, so two modules can both have a type called Page.
func schemaName(t reflect.Type, hint string) string {
	name := huma.DefaultSchemaNamer(t, hint)
	named := t
	for named.Kind() == reflect.Pointer || named.Kind() == reflect.Slice {
		named = named.Elem()
	}
	pkg := named.PkgPath()
	if named.Name() == "" || pkg == "" || strings.Contains(pkg, "/internal/platform/") {
		return name
	}
	prefix := pascal(pkg[strings.LastIndex(pkg, "/")+1:])
	if strings.HasPrefix(name, prefix) {
		return name
	}
	return prefix + name
}

// finalize makes the registry ready to serve and to document: extra body fields are stripped, not
// rejected (a client may send fields a newer contract adds), and the schema of an
// issue path is a string or a number.
func (a *API) finalize() {
	seen := map[*huma.Schema]bool{}
	for name, s := range a.reg.Map() {
		stripAdditional(s, seen)
		if name == "ValidationIssue" {
			s.Properties["path"].Items = &huma.Schema{OneOf: []*huma.Schema{{Type: "string"}, {Type: "number"}}}
		}
	}
}

// stripAdditional drops additionalProperties:false from s and the schemas nested in it. The
// validator then accepts unknown fields and the decoder ignores them.
func stripAdditional(s *huma.Schema, seen map[*huma.Schema]bool) {
	if s == nil || seen[s] {
		return
	}
	seen[s] = true
	if v, ok := s.AdditionalProperties.(bool); ok && !v {
		s.AdditionalProperties = nil
	}
	for _, p := range s.Properties {
		stripAdditional(p, seen)
	}
	stripAdditional(s.Items, seen)
	if inner, ok := s.AdditionalProperties.(*huma.Schema); ok {
		stripAdditional(inner, seen)
	}
	for _, group := range [][]*huma.Schema{s.OneOf, s.AnyOf, s.AllOf} {
		for _, c := range group {
			stripAdditional(c, seen)
		}
	}
}

// Spec returns the OpenAPI 3.1 document of a view as JSON. It is available after Handler.
func (a *API) Spec(v View) ([]byte, error) {
	if !a.sealed {
		return nil, fmt.Errorf("api: Spec before Handler")
	}
	b, ok := a.docs.built[v]
	if !ok {
		return nil, fmt.Errorf("api: unknown view %q", v)
	}
	return b, nil
}

// buildSpecs renders both views once; the document does not change while the server runs.
func (a *API) buildSpecs() error {
	raw, err := json.Marshal(a.huma.OpenAPI())
	if err != nil {
		return fmt.Errorf("marshal the OpenAPI document: %w", err)
	}
	a.docs.built = map[View][]byte{}
	for _, v := range []View{ViewInternal, ViewPublic} {
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			return fmt.Errorf("read the OpenAPI document: %w", err)
		}
		constify(root)
		if v == ViewPublic {
			filterPublic(root)
			secure(root)
		}
		pruneComponents(root)
		out, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return fmt.Errorf("render the OpenAPI document: %w", err)
		}
		a.docs.built[v] = append(out, '\n')
	}
	return nil
}

// constify turns an enum with a single value into a const, and drops the integer sizes huma adds. An enum of a
// nullable type also lists null: the values are those of the wire, and a client generated from the document reads
// the field as nullable.
func constify(v any) {
	switch t := v.(type) {
	case map[string]any:
		constifySchema(t)
		for _, c := range t {
			constify(c)
		}
	case []any:
		for _, c := range t {
			constify(c)
		}
	}
}

// constifySchema rewrites the keywords of one schema object.
func constifySchema(t map[string]any) {
	if values, ok := t["enum"].([]any); ok && slices.Contains(typeNames(t["type"]), "null") && !slices.Contains(values, nil) {
		t["enum"] = append(values, nil)
	}
	if values, ok := t["enum"].([]any); ok && len(values) == 1 {
		t["const"] = values[0]
		delete(t, "enum")
	}
	// The wire has plain JSON numbers: int32 and int64 formats would make a generated client use sized types.
	if f, ok := t["format"].(string); ok && (f == "int32" || f == "int64") {
		delete(t, "format")
	}
}

// typeNames is the type of a schema as a list: `type` is a string or a list of strings.
func typeNames(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return []any{v}
}

// filterPublic keeps the operations of audience public that are done.
func filterPublic(root map[string]any) {
	paths, _ := root["paths"].(map[string]any)
	for path, item := range paths {
		ops, _ := item.(map[string]any)
		for method, o := range ops {
			op, _ := o.(map[string]any)
			if op["x-audience"] != string(AudiencePublic) || op["x-status"] != string(StatusDone) {
				delete(ops, method)
			}
		}
		if len(ops) == 0 {
			delete(paths, path)
		}
	}
}

// pruneComponents removes the schemas that nothing references, until none is left to remove.
func pruneComponents(root map[string]any) {
	comps, _ := root["components"].(map[string]any)
	schemas, _ := comps["schemas"].(map[string]any)
	for removed := schemas != nil; removed; {
		removed = removeUnreferenced(root, schemas)
	}
}

// removeUnreferenced deletes the schemas no other part of the document points to, and reports
// whether it deleted any.
func removeUnreferenced(root, schemas map[string]any) bool {
	refs := map[string]bool{}
	for k, v := range root {
		if k != "components" {
			collectRefs(v, refs)
		}
	}
	for _, s := range schemas {
		collectRefs(s, refs)
	}
	removed := false
	for name := range schemas {
		if !refs["#/components/schemas/"+name] {
			delete(schemas, name)
			removed = true
		}
	}
	return removed
}

func collectRefs(v any, out map[string]bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, c := range t {
			if ref, ok := c.(string); ok && k == "$ref" {
				out[ref] = true
			} else {
				collectRefs(c, out)
			}
		}
	case []any:
		for _, c := range t {
			collectRefs(c, out)
		}
	}
}

// Operations lists the metadata of every registered operation, sorted by id. The MCP server reads
// it at runtime to derive its tools.
func (a *API) Operations() []Info {
	var out []Info
	for _, e := range a.entries {
		if e.info != nil {
			out = append(out, *e.info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// pathParamPattern is a `{name}` segment of a route path.
var pathParamPattern = regexp.MustCompile(`\{([^}/]+)\}`)

// mustBindPathParams panics when a `{name}` of the path has no `path:` field in the input type: huma skips the
// fields of an unexported embedded struct, so the route would answer 404 for every request.
func (oc *opContext) mustBindPathParams() {
	bound := map[string]bool{}
	for _, p := range oc.doc.Parameters {
		if p.In == "path" {
			bound[p.Name] = true
		}
	}
	for _, m := range pathParamPattern.FindAllStringSubmatch(oc.op.Path, -1) {
		if !bound[m[1]] {
			panic(fmt.Sprintf("api: operation %q: path parameter {%s} is not bound by its input type", oc.op.ID, m[1]))
		}
	}
}
