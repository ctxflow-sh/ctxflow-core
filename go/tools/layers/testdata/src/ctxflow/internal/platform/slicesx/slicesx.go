// Package slicesx may declare general utilities: it is under internal/platform.
package slicesx

func Ptr[T any](v T) *T { return &v }
