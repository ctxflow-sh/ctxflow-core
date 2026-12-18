package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

// Optional is an optional typed query parameter: huma refuses a pointer there, so the field holds an Optional[T] and
// IsSet tells an absent value from a zero one. The schema, the validation tags and the parsing are those of T.
type Optional[T any] struct {
	Value T
	IsSet bool
}

// Schema is the schema of T.
func (o Optional[T]) Schema(r huma.Registry) *huma.Schema {
	return huma.SchemaFromType(r, reflect.TypeOf(o.Value))
}

// Receiver is where huma parses the value.
func (o *Optional[T]) Receiver() reflect.Value { return reflect.ValueOf(o).Elem().Field(0) }

// OnParamSet records whether the request carried the parameter.
func (o *Optional[T]) OnParamSet(isSet bool, _ any) { o.IsSet = isSet }
