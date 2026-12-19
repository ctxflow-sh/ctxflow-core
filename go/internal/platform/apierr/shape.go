package apierr

import (
	"reflect"
	"strings"
)

// Kind is the JSON kind of a value in a data payload.
type Kind string

// The kinds a data payload is made of.
const (
	KindString  Kind = "string"
	KindNumber  Kind = "number"
	KindBoolean Kind = "boolean"
	KindArray   Kind = "array"
	KindObject  Kind = "object"
	KindAny     Kind = "any" // a string or a number (the path of a validation issue)
)

// Shape describes a data payload the way it is on the wire, for a client generator that reads the catalogue.
type Shape struct {
	Kind Kind
	// Name is the Go type name of an object.
	Name string
	// Enum lists the allowed values of a string.
	Enum []string
	// Nullable is true when the value may be null.
	Nullable bool
	// Elem is the element of an array.
	Elem *Shape
	// Fields are the properties of an object, in declaration order.
	Fields []Field
}

// Field is one property of an object Shape.
type Field struct {
	Name  string
	Shape Shape
}

// DataShape is the wire shape of the data payload of c, or nil when c carries none.
func DataShape(c Code) *Shape {
	t := DataType(c)
	if t == nil {
		return nil
	}
	s := shapeOf(t)
	return &s
}

func shapeOf(t reflect.Type) Shape {
	switch t.Kind() {
	case reflect.Pointer:
		s := shapeOf(t.Elem())
		s.Nullable = true
		return s
	case reflect.Slice:
		e := shapeOf(t.Elem())
		return Shape{Kind: KindArray, Elem: &e}
	case reflect.Interface:
		return Shape{Kind: KindAny}
	case reflect.String:
		return Shape{Kind: KindString}
	case reflect.Bool:
		return Shape{Kind: KindBoolean}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		return Shape{Kind: KindNumber}
	case reflect.Struct:
		s := Shape{Kind: KindObject, Name: t.Name()}
		for f := range t.Fields() {
			name, _, _ := cutComma(f.Tag.Get("json"))
			fs := shapeOf(f.Type)
			if enum := f.Tag.Get("enum"); enum != "" {
				fs.Enum = splitComma(enum)
			}
			s.Fields = append(s.Fields, Field{Name: name, Shape: fs})
		}
		return s
	default:
		panic("apierr: no wire shape for " + t.String())
	}
}

func cutComma(s string) (string, string, bool) { return strings.Cut(s, ",") }

func splitComma(s string) []string { return strings.Split(s, ",") }
