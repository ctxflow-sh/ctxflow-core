package api

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// InlineRefs returns v (a JSON Schema as decoded JSON) with every reference to a component replaced by the component,
// which lookup finds by name. A reference to an unknown component, or to one that is already being inlined (a recursive
// type), becomes an open schema. What stands beside a `$ref`, such as a description, is kept and wins over the component.
func InlineRefs(v any, lookup func(name string) (any, bool)) any {
	return inline(v, lookup, nil)
}

func inline(v any, lookup func(name string) (any, bool), active []string) any {
	switch t := v.(type) {
	case map[string]any:
		if ref, ok := t["$ref"].(string); ok {
			return inlineRef(t, strings.TrimPrefix(ref, "#/components/schemas/"), lookup, active)
		}
		out := make(map[string]any, len(t))
		for k, c := range t {
			out[k] = inline(c, lookup, active)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, c := range t {
			out[i] = inline(c, lookup, active)
		}
		return out
	}
	return v
}

// inlineRef is the component called name in place of the schema t that points to it, with what stands beside the
// reference.
func inlineRef(t map[string]any, name string, lookup func(name string) (any, bool), active []string) map[string]any {
	out := map[string]any{}
	if target, found := lookup(name); found && !slices.Contains(active, name) {
		if m, ok := inline(target, lookup, append(slices.Clone(active), name)).(map[string]any); ok {
			out = m
		}
	}
	for k, c := range t {
		if k != "$ref" {
			out[k] = inline(c, lookup, active)
		}
	}
	return out
}

// FlattenObject returns the properties and the required names of an object schema as one flat object. An allOf is merged
// in. A union (anyOf, oneOf) offers the properties of every branch and requires only what every branch requires; a
// property that is a literal in each branch (a discriminator) becomes an enum of them.
func FlattenObject(s map[string]any) (map[string]any, []string) {
	props := map[string]any{}
	if p, ok := s["properties"].(map[string]any); ok {
		maps.Copy(props, p)
	}
	required := stringList(s["required"])
	for _, member := range objectList(s["allOf"]) {
		p, r := FlattenObject(member)
		maps.Copy(props, p)
		required = append(required, r...)
	}
	branches := objectList(s["anyOf"])
	if len(branches) == 0 {
		branches = objectList(s["oneOf"])
	}
	return props, append(required, mergeBranches(props, branches)...)
}

// branch is one member of a union, flattened.
type branch struct {
	props    map[string]any
	required []string
}

// mergeBranches adds the properties of the branches to props and returns the names every branch requires.
func mergeBranches(props map[string]any, schemas []map[string]any) []string {
	var branches []branch
	for _, b := range schemas {
		p, r := FlattenObject(b)
		branches = append(branches, branch{p, r})
		for name, v := range p {
			if known, ok := props[name]; ok {
				props[name] = mergeProperty(known, v)
			} else {
				props[name] = v
			}
		}
	}
	if len(branches) == 0 {
		return nil
	}
	var common []string
	for _, name := range branches[0].required {
		if every(branches, func(b branch) bool { return slices.Contains(b.required, name) }) {
			common = append(common, name)
		}
	}
	return common
}

func every[T any](items []T, ok func(T) bool) bool {
	for _, it := range items {
		if !ok(it) {
			return false
		}
	}
	return true
}

func objectList(v any) []map[string]any {
	items, _ := v.([]any)
	var out []map[string]any
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func stringList(v any) []string {
	items, _ := v.([]any)
	var out []string
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// literals are the values a property fixes (const or enum), nil when it is free.
func literals(v any) []any {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	if c, ok := m["const"]; ok {
		return []any{c}
	}
	e, _ := m["enum"].([]any)
	return e
}

// mergeProperty joins the schemas of one property from two branches: fixed values join as an enum, otherwise the first stays.
func mergeProperty(first, second any) any {
	a, b := literals(first), literals(second)
	if a == nil || b == nil {
		return first
	}
	merged := map[string]any{}
	base, _ := first.(map[string]any) // literals returned values, so first is a map
	for k, v := range base {
		if k != "const" && k != "enum" {
			merged[k] = v
		}
	}
	var values []any
	for _, v := range append(slices.Clone(a), b...) {
		if !slices.ContainsFunc(values, func(x any) bool { return fmt.Sprint(x) == fmt.Sprint(v) }) {
			values = append(values, v)
		}
	}
	merged["enum"] = values
	return merged
}
