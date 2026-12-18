package api

import (
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Nullable is an object that may be null: a field of this type is the schema of T or null, and marshals as null when
// V is nil. (A pointer field cannot carry the nullable tag when it holds an object.)
type Nullable[T any] struct{ V *T }

// Of wraps a pointer.
func Of[T any](v *T) Nullable[T] { return Nullable[T]{V: v} }

// MarshalJSON writes null for no value, else the value.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.V == nil {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// UnmarshalJSON reads null as no value.
func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		n.V = nil
		return nil
	}
	n.V = new(T)
	return json.Unmarshal(b, n.V)
}

// Schema is T or null.
func (Nullable[T]) Schema(r huma.Registry) *huma.Schema {
	inner := r.Schema(reflect.TypeFor[T](), true, "")
	return &huma.Schema{OneOf: []*huma.Schema{inner, {Type: huma.TypeNull}}}
}
