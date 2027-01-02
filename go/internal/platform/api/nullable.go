package api

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Nullable is an object that may be null on the wire. huma cannot mark a pointer to a struct nullable (the field is a
// $ref), so the field holds a Nullable[T] and the document says "T or null". A nil Value is JSON null.
type Nullable[T any] struct {
	Value *T
}

// NullableOf is a Nullable holding what v points to, or null for nil.
func NullableOf[T any](v *T) Nullable[T] {
	if v == nil {
		return Nullable[T]{}
	}
	return Some(*v)
}

// Some is a Nullable holding v.
func Some[T any](v T) Nullable[T] { return Nullable[T]{Value: &v} }

// MarshalJSON writes null for no value, else the value.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(n.Value)
}

// UnmarshalJSON reads null as no value.
func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		n.Value = nil
		return nil
	}
	n.Value = new(T)
	return json.Unmarshal(b, n.Value)
}

// Schema is T or null.
func (Nullable[T]) Schema(r huma.Registry) *huma.Schema {
	return &huma.Schema{AnyOf: []*huma.Schema{
		r.Schema(reflect.TypeFor[T](), true, ""),
		{Type: huma.TypeNull},
	}}
}

// AnyValue is any JSON value on the wire, null included. An empty value is left out by `omitempty`.
type AnyValue json.RawMessage

// MarshalJSON writes the value as it is.
func (v AnyValue) MarshalJSON() ([]byte, error) { return json.RawMessage(v).MarshalJSON() }

// Schema is any value or null: some validators read an empty schema alone as "not null".
func (AnyValue) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{AnyOf: []*huma.Schema{{}, {Type: huma.TypeNull}}}
}

// Either is a value of one of two types on the wire: the document says "A or B". Set A or B; the one that is set is
// written (A first). Neither set is JSON null.
type Either[A, B any] struct {
	A *A
	B *B
}

// MarshalJSON writes the value that is set.
func (e Either[A, B]) MarshalJSON() ([]byte, error) {
	switch {
	case e.A != nil:
		return json.Marshal(e.A)
	case e.B != nil:
		return json.Marshal(e.B)
	}
	return []byte("null"), nil
}

// Schema is A or B.
func (Either[A, B]) Schema(r huma.Registry) *huma.Schema {
	return &huma.Schema{AnyOf: []*huma.Schema{
		r.Schema(reflect.TypeFor[A](), true, ""),
		r.Schema(reflect.TypeFor[B](), true, ""),
	}}
}

// Maybe is a value of a body that may be absent, null or set; Set is true when the key is in the body (null included).
// The document says "T or null".
type Maybe[T any] struct {
	Set   bool
	Value *T
}

// UnmarshalJSON reads null as a set key with no value.
func (m *Maybe[T]) UnmarshalJSON(b []byte) error {
	m.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		m.Value = nil
		return nil
	}
	m.Value = new(T)
	return json.Unmarshal(b, m.Value)
}

// MarshalJSON writes null for no value, else the value.
func (m Maybe[T]) MarshalJSON() ([]byte, error) {
	if m.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(m.Value)
}

// Schema says "T or null".
func (Maybe[T]) Schema(r huma.Registry) *huma.Schema {
	return Nullable[T]{}.Schema(r)
}
