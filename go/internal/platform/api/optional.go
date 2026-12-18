package api

import (
	"net/url"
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

// present is what an Optional says about itself to markPresent.
type present interface{ markPresent() }

func (o *Optional[T]) markPresent() { o.IsSet = true }

// markPresent sets every Optional field of the input whose query parameter is in the request, empty or not: huma
// reports a parameter with an empty value as not set, where the TypeScript core reads it as the empty string.
func markPresent(in any, query any) {
	values, ok := query.(url.Values)
	if !ok {
		return
	}
	markStruct(reflect.ValueOf(in).Elem(), values)
}

func markStruct(v reflect.Value, values url.Values) {
	if v.Kind() != reflect.Struct {
		return
	}
	t := v.Type()
	for i := range t.NumField() {
		f, field := v.Field(i), t.Field(i)
		if field.Anonymous && field.IsExported() {
			markStruct(f, values)
			continue
		}
		name := field.Tag.Get("query")
		if name == "" || !field.IsExported() || !f.CanAddr() {
			continue
		}
		if p, ok := f.Addr().Interface().(present); ok && values.Has(name) {
			p.markPresent()
		}
	}
}
