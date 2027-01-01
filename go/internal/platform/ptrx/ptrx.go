// Package ptrx makes pointers to values and reads through them.
package ptrx

import "fmt"

// Or is what p points to, or the zero value for nil.
func Or[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// NilIfZero is nil for the zero value of v, else a pointer to a copy of it.
func NilIfZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// Text is the text of what v points to, or nil for nil.
func Text[T fmt.Stringer](v *T) *string {
	if v == nil {
		return nil
	}
	text := (*v).String()
	return &text
}

// Apply writes what value points to on field; a nil value leaves field as it is.
func Apply[T any](field, value *T) {
	if value != nil {
		*field = *value
	}
}
