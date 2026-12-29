package api

import (
	"fmt"
	"maps"
	"slices"

	"github.com/danielgtaylor/huma/v2"
)

// paramDescriptions describes the parameters that mean the same in every operation that takes them, for a field with
// no `doc` of its own.
var paramDescriptions = map[string]string{
	"projectId":     "The project id, from listProjects.",
	"environmentId": "The environment id, from listEnvironments.",
}

// describeParams writes the shared description of a parameter that has none.
func (oc *opContext) describeParams() {
	for _, p := range oc.doc.Parameters {
		if p.Description == "" {
			p.Description = paramDescriptions[p.Name]
		}
	}
}

// mustDescribe panics when a public operation has a path or query parameter, or a top-level field of its JSON body,
// with no description: the public document, the command line and the MCP tools show it.
func (oc *opContext) mustDescribe() {
	if oc.op.Audience != AudiencePublic {
		return
	}
	for _, p := range oc.doc.Parameters {
		if (p.In == "path" || p.In == "query") && p.Description == "" {
			panic(fmt.Sprintf("api: operation %q: %s parameter %q has no description", oc.op.ID, p.In, p.Name))
		}
	}
	if oc.doc.RequestBody == nil {
		return
	}
	if media := oc.doc.RequestBody.Content["application/json"]; media != nil {
		oc.mustDescribeFields(media.Schema)
	}
}

// mustDescribeFields checks the properties of a body schema, those of every branch of a union included.
func (oc *opContext) mustDescribeFields(body *huma.Schema) {
	s := oc.api.deref(body)
	if s == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		if name != "$schema" && !oc.api.described(s.Properties[name]) {
			panic(fmt.Sprintf("api: operation %q: body field %q has no description", oc.op.ID, name))
		}
	}
	for _, branch := range slices.Concat(s.OneOf, s.AnyOf, s.AllOf) {
		oc.mustDescribeFields(branch)
	}
}

// described is true when a schema has a description: its own, beside a `$ref`, on the schema it points to or on a
// branch of its union.
func (a *API) described(s *huma.Schema) bool {
	if s == nil {
		return false
	}
	if s.Description != "" {
		return true
	}
	if s.Ref != "" {
		return a.described(a.reg.SchemaFromRef(s.Ref))
	}
	return slices.ContainsFunc(slices.Concat(s.OneOf, s.AnyOf, s.AllOf), a.described)
}
