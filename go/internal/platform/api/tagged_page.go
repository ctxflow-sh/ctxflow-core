package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Tagged is a row type that names the page it fills: the value of the `level` of a TaggedPage of it.
type Tagged interface{ Tag() string }

// TaggedPage is a keyset page whose rows are of one of two kinds, and `level` says which. The document describes it as
// one of two shapes, each with its own `level` and its own rows, so a client narrows on `level`.
type TaggedPage[A, B Tagged] struct {
	Level      string           `json:"level"`
	Items      Either[[]A, []B] `json:"items"`
	NextCursor *string          `json:"nextCursor" nullable:"true"`
}

// Schema is the page of A rows or the page of B rows.
func (TaggedPage[A, B]) Schema(r huma.Registry) *huma.Schema {
	shape := func(tag string, rows reflect.Type) *huma.Schema {
		return &huma.Schema{
			Type: huma.TypeObject,
			Properties: map[string]*huma.Schema{
				"level":      {Type: huma.TypeString, Const: tag},
				"items":      {Type: huma.TypeArray, Items: r.Schema(rows, true, "")},
				"nextCursor": {AnyOf: []*huma.Schema{{Type: huma.TypeString}, {Type: huma.TypeNull}}},
			},
			Required: []string{"level", "items", "nextCursor"},
		}
	}
	var a A
	var b B
	return &huma.Schema{OneOf: []*huma.Schema{
		shape(a.Tag(), reflect.TypeFor[A]()),
		shape(b.Tag(), reflect.TypeFor[B]()),
	}}
}
