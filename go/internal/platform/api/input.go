package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// opContext is what the layer knows about one operation while it answers a request: the
// declaration, the Go input type and the document entry. The per-operation middleware puts it in
// the request context so the error hook can word and order validation issues like zod does.
type opContext struct {
	api         *API
	op          Operation
	input       reflect.Type
	doc         *huma.Operation
	queryParams []queryParam
}

type opContextKey struct{}

const defaultMaxBody = 1 << 20 // huma's own default for MaxBodyBytes

// checkInput restores what huma does differently from the TypeScript core, before huma parses
// the request. It returns the VALIDATION envelope, or nil when the request is fine.
func (oc *opContext) checkInput(r *http.Request) *envelope {
	errs := oc.checkQuery(r)
	errs = append(errs, oc.checkBody(r)...)
	if len(errs) == 0 {
		return nil
	}
	return oc.validation(errs)
}

// detail builds a validation error at a huma location with its final (zod-like) message.
func detail(location, message string, value any) *huma.ErrorDetail {
	return &huma.ErrorDetail{Location: location, Message: message, Value: value}
}

// checkBody handles the bodies zod and huma read differently. A required object body that is
// empty, null or not an object is one issue at the root ("expected object, received undefined");
// an array is read as an empty object, so each required field is reported, as in TS.
func (oc *opContext) checkBody(r *http.Request) []error {
	rb := oc.doc.RequestBody
	if rb == nil || !rb.Required || !isJSON(r.Header.Get("Content-Type")) {
		return nil
	}
	media := rb.Content["application/json"]
	if media == nil || media.Schema == nil || oc.api.deref(media.Schema).Type != huma.TypeObject {
		return nil
	}
	limit := oc.op.MaxBodyBytes
	if limit <= 0 {
		limit = defaultMaxBody
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		// Put back what was read: huma answers 413 or the read error itself.
		r.Body = readCloser{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
		return nil
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if len(bytes.TrimSpace(body)) == 0 {
		return []error{detail("body", expectedObject("undefined"), nil)}
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return nil // malformed: huma answers it
	}
	switch t := v.(type) {
	case map[string]any:
		return nil
	case []any:
		r.Body, r.ContentLength = io.NopCloser(strings.NewReader("{}")), 2
		return nil
	default:
		return []error{detail("body", expectedObject(jsType(t)), nil)}
	}
}

func expectedObject(received string) string {
	return "Invalid input: expected object, received " + received
}

type readCloser struct {
	io.Reader
	io.Closer
}

func isJSON(contentType string) bool {
	if contentType == "" {
		return true
	}
	media, _, _ := strings.Cut(contentType, ";")
	media = strings.ToLower(strings.TrimSpace(media))
	return media == "application/json" || strings.HasSuffix(media, "+json")
}

// jsType names a decoded JSON value the way JavaScript's typeof does in a zod message.
func jsType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64, int, int64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	default:
		return "object"
	}
}

// validation is the VALIDATION envelope of huma errors: zod-like messages, in the order the
// fields are declared in the input.
func (oc *opContext) validation(errs []error) *envelope {
	type ranked struct {
		issue apierr.ValidationIssue
		rank  []int
	}
	var all []ranked
	for _, err := range errs {
		var d *huma.ErrorDetail
		if !asDetail(err, &d) {
			continue
		}
		kind, _, _ := strings.Cut(d.Location, ".")
		issue := issueOf(d.Location, d.Message)
		issue.Message = oc.zodMessage(d)
		all = append(all, ranked{issue, oc.rank(kind, issue.Path)})
	}
	slices.SortStableFunc(all, func(a, b ranked) int { return slices.Compare(a.rank, b.rank) })
	issues := make([]apierr.ValidationIssue, len(all))
	for i, r := range all {
		issues[i] = r.issue
	}
	return newEnvelope(apierr.Validation, true, "", apierr.ValidationData{Issues: issues})
}

// rank is the position of an issue in the declaration of the input: the field of the input
// struct first, then the fields of the body down the path.
func (oc *opContext) rank(kind string, path []any) []int {
	in := derefType(oc.input)
	if in.Kind() != reflect.Struct {
		return []int{0}
	}
	for i := range in.NumField() {
		f := in.Field(i)
		match := kind == "body" && f.Name == "Body"
		if !match && kind != "body" && len(path) > 0 {
			name, _ := path[0].(string)
			match = name != "" && f.Tag.Get(kind) == name
		}
		if match {
			if kind == "body" {
				return append([]int{i}, bodyRank(f.Type, path)...)
			}
			return []int{i}
		}
	}
	return []int{in.NumField()}
}

// bodyRank ranks a path inside a body type: the field index for a name, the position for an index.
func bodyRank(t reflect.Type, path []any) []int {
	var out []int
	t = derefType(t)
	for _, seg := range path {
		switch s := seg.(type) {
		case int:
			out = append(out, s)
			if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
				t = derefType(t.Elem())
			}
		case string:
			idx := -1
			if t.Kind() == reflect.Struct {
				idx = fieldByJSON(t, s)
			}
			if idx < 0 {
				return append(out, 1<<20)
			}
			out = append(out, idx)
			t = derefType(t.Field(idx).Type)
		}
	}
	return out
}

func fieldByJSON(t reflect.Type, name string) int {
	for i := range t.NumField() {
		tag, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if tag == "" {
			tag = t.Field(i).Name
		}
		if tag == name {
			return i
		}
	}
	return -1
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// deref resolves a schema reference.
func (a *API) deref(s *huma.Schema) *huma.Schema {
	for s != nil && s.Ref != "" {
		s = a.reg.SchemaFromRef(s.Ref)
	}
	return s
}

// typeAt is the JSON type of the value an issue points to, "" when the document does not say.
func (oc *opContext) typeAt(kind string, path []any) string {
	var s *huma.Schema
	if kind == "body" {
		s = oc.bodySchemaAt(path)
	} else if len(path) == 1 {
		for _, p := range oc.doc.Parameters {
			if p.In == kind && p.Name == path[0] {
				s = p.Schema
			}
		}
	}
	if s = oc.api.deref(s); s == nil {
		return ""
	}
	return s.Type
}

// bodySchemaAt follows path from the schema of the request body.
func (oc *opContext) bodySchemaAt(path []any) *huma.Schema {
	rb := oc.doc.RequestBody
	if rb == nil || rb.Content["application/json"] == nil {
		return nil
	}
	s := rb.Content["application/json"].Schema
	for _, seg := range path {
		if s = oc.api.deref(s); s == nil {
			return nil
		}
		if name, ok := seg.(string); ok {
			s = s.Properties[name]
		} else {
			s = s.Items
		}
	}
	return s
}

// checkProjectInBody panics when a project-scoped operation has a projectId in its body: the
// guard rule for keys limited to one project reads only the path and the query.
func (oc *opContext) checkProjectInBody() {
	if oc.op.Scope != ScopeProject || oc.doc.RequestBody == nil {
		return
	}
	media := oc.doc.RequestBody.Content["application/json"]
	if media == nil {
		return
	}
	if s := oc.api.deref(media.Schema); s != nil {
		if _, has := s.Properties["projectId"]; has {
			panic(fmt.Sprintf("api: operation %q: a project-scoped operation takes projectId in the path or the query, not in the body", oc.op.ID))
		}
	}
}
