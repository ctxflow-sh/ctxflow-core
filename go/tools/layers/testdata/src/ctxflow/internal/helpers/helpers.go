// Package helpers has the cases of the "general utilities live in internal/platform" rule.
package helpers

import (
	"cmp"
	"context"
	"time"

	"ctxflow/internal/projects"

	"github.com/google/uuid"
)

// Predeclared and standard-library types only: a general utility.
func ptr[T any](v T) *T { return &v } // want `ptr is a general utility`

func mapRows[T, U any](in []T, f func(T) (U, error)) ([]U, error) { // want `mapRows is a general utility`
	return nil, nil
}

func sortedKeys[K cmp.Ordered, V any](m map[K]V) []K { return nil } // want `sortedKeys is a general utility`

func found[T any](v T, err error) (T, bool, error) { return v, true, err } // want `found is a general utility`

func at[T any](ctx context.Context, d time.Duration, f func(context.Context) T) T { // want `at is a general utility`
	return f(ctx)
}

func sum[T interface{ ~int | ~float64 }](in []T) T { var z T; return z } // want `sum is a general utility`

// A type of this module, in a parameter, a result, a nested type or a constraint: domain code, allowed.
func firstProject[T any](in []T, p projects.Project) T { return in[0] }

func listProjects[T any](v T) []*projects.Project { return nil }

func byID[T any](m map[string]func(T) projects.Project) {}

func withConstraint[T interface{ Project() projects.Project }](v T) {}

func viaGeneric[T any](v projects.Box[T]) {}

// A third-party type is not standard library: not reported (it is not a general utility of the language).
func scan[T any](id uuid.UUID) []T { return nil }

// Not generic, or a method: allowed.
func plain(v int) *int { return &v }

type holder struct{}

func (holder) method() {}

// An alias is read through: an alias of a type of this module is domain code, an alias of a standard-library type is not.
type project = projects.Project

type names = []string

func viaAlias[T any](v T, p project) {}

func ofNames[T any](v T, n names) {} // want `ofNames is a general utility`

// A method of a generic type is a method: allowed.
type bag[T any] struct{ items []T }

func (b *bag[T]) put(v T) { b.items = append(b.items, v) }
