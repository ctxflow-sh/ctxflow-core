package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Figure is a measure that may be missing, as it is on the wire: a status that says whether the value is there, and the
// reason, the integration that unlocks it and the docs path when it is partial or unavailable. The document describes
// it as one of three shapes, so a client can tell by `status` whether `value` is set.
type Figure[T any] struct {
	Status     string      `json:"status" enum:"available,partial,unavailable"`
	Value      Nullable[T] `json:"value"`
	Reason     *string     `json:"reason" nullable:"true"`
	UnlockedBy *string     `json:"unlockedBy" nullable:"true"`
	DocsPath   *string     `json:"docsPath" nullable:"true"`
}

// Schema is the available shape (value, no reason), the partial one (value and reason) or the unavailable one (no
// value, a reason).
func (Figure[T]) Schema(r huma.Registry) *huma.Schema {
	text := &huma.Schema{Type: huma.TypeString}
	maybeText := &huma.Schema{AnyOf: []*huma.Schema{text, {Type: huma.TypeNull}}}
	null := &huma.Schema{Type: huma.TypeNull}
	value := r.Schema(reflect.TypeFor[T](), true, "")
	shape := func(status string, value, reason, other *huma.Schema) *huma.Schema {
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
	}
	return &huma.Schema{OneOf: []*huma.Schema{
		shape("available", value, null, null),
		shape("partial", value, text, maybeText),
		shape("unavailable", null, text, maybeText),
	}}
}
