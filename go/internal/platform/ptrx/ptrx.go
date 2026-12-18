// Package ptrx makes pointers to values.
package ptrx

// To is a pointer to a copy of v.
func To[T any](v T) *T { return &v }
