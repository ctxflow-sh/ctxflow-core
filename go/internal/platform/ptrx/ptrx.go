// Package ptrx makes pointers to values.
package ptrx

// To is a pointer to a copy of v.
func To[T any](v T) *T { return &v }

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
