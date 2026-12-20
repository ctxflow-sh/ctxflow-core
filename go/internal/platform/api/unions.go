package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Registry is the registry of the schemas of the document: a domain type that describes itself (a `Schema` method)
// takes it without importing the contract library.
type Registry = huma.Registry

// Context is the request of an input type's `Resolve` method: it fills or checks the input after the contract decoded it.
type Context = huma.Context

// Schema is the schema of a type in the document, the result of a `Schema` method.
type Schema = huma.Schema

// Tagged is a row type that names the page it fills: the value of the `level` of a TaggedPage of it.
type Tagged interface{ Tag() string }

// typeName is the name of a type in a component name: the type name, and List before the name of the element of a slice.
func typeName(t reflect.Type) string {
	if t.Kind() == reflect.Slice {
		return "List" + typeName(t.Elem())
	}
	return huma.DefaultSchemaNamer(t, "")
}

// register adds a named schema to the document once and returns the reference to it.
func register(r huma.Registry, name string, build func() *huma.Schema) *huma.Schema {
	if _, ok := r.Map()[name]; !ok {
		built := build()
		built.PrecomputeMessages()
		r.Map()[name] = built
	}
	return &huma.Schema{Ref: "#/components/schemas/" + name}
}

// FigureSchema describes a figure of T: one of three shapes, by `status` (available: a value and no reason; partial: a
// value and a reason; unavailable: no value and a reason). The figure and each shape are named components, so a client
// keeps the type names: prefix+Name of T for the figure, and that name plus Available, Partial or Unavailable.
func FigureSchema[T any](r huma.Registry, prefix string) *huma.Schema {
	name := prefix + typeName(reflect.TypeFor[T]())
	return register(r, name, func() *huma.Schema {
		text := &huma.Schema{Type: huma.TypeString}
		maybeText := &huma.Schema{AnyOf: []*huma.Schema{text, {Type: huma.TypeNull}}}
		null := &huma.Schema{Type: huma.TypeNull}
		value := r.Schema(reflect.TypeFor[T](), true, "")
		shape := func(status string, value, reason, other *huma.Schema) *huma.Schema {
			return register(r, name+pascal(status), func() *huma.Schema {
				return &huma.Schema{
					Type: huma.TypeObject,
					Properties: map[string]*huma.Schema{
						"status":     {Type: huma.TypeString, Const: status},
						"value":      value,
						"reason":     reason,
						"unlockedBy": other,
						"docsPath":   other,
					},
					Required: []string{"status", "value", "reason", "unlockedBy", "docsPath"},
				}
			})
		}
		return &huma.Schema{OneOf: []*huma.Schema{
			shape("available", value, null, null),
			shape("partial", value, text, maybeText),
			shape("unavailable", null, text, maybeText),
		}}
	})
}

// TaggedPageSchema describes a keyset page whose rows are of one of two kinds, and `level` says which: the page and its
// two shapes are named components (name, and name plus the level in Pascal case).
func TaggedPageSchema[A, B Tagged](r huma.Registry, name string) *huma.Schema {
	return register(r, name, func() *huma.Schema {
		one := 1
		shape := func(tag string, rows reflect.Type) *huma.Schema {
			return register(r, name+pascal(tag), func() *huma.Schema {
				return &huma.Schema{
					Type: huma.TypeObject,
					Properties: map[string]*huma.Schema{
						"level":      {Type: huma.TypeString, Const: tag},
						"items":      {Type: huma.TypeArray, Items: r.Schema(rows, true, "")},
						"nextCursor": {AnyOf: []*huma.Schema{{Type: huma.TypeString, MinLength: &one}, {Type: huma.TypeNull}}},
					},
					Required: []string{"level", "items", "nextCursor"},
				}
			})
		}
		var a A
		var b B
		return &huma.Schema{OneOf: []*huma.Schema{shape(a.Tag(), reflect.TypeFor[A]()), shape(b.Tag(), reflect.TypeFor[B]())}}
	})
}
