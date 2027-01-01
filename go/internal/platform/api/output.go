package api

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Output is the answer of a handler that has a JSON body.
type Output[T any] struct{ Body T }

// Run is a use case of a tenant: it takes the input of an operation and gives a V.
type Run[I, V any] func(context.Context, tenant.Context, *I) (V, error)

// Respond is the handler that runs a use case and answers with its result as convert writes it.
func Respond[I, V, B any](run Run[I, V], convert func(V) B) func(context.Context, guard.Tenant, *I) (*Output[B], error) {
	return func(ctx context.Context, t guard.Tenant, in *I) (*Output[B], error) {
		v, err := run(ctx, tenant.From(t), in)
		if err != nil {
			return nil, err
		}
		return &Output[B]{Body: convert(v)}, nil
	}
}

// RespondList is Respond for a list, converted element by element.
func RespondList[I, V, B any](run Run[I, []V], convert func(V) B) func(context.Context, guard.Tenant, *I) (*Output[[]B], error) {
	return Respond(run, func(in []V) []B { return slicesx.Map(in, convert) })
}

// NoContent is the handler of an operation that answers with no body: it runs run for the caller.
func NoContent[I any](run func(ctx context.Context, c tenant.Context, in *I) error) func(context.Context, guard.Tenant, *I) (*struct{}, error) {
	return func(ctx context.Context, t guard.Tenant, in *I) (*struct{}, error) {
		if err := run(ctx, tenant.From(t), in); err != nil {
			return nil, err
		}
		return &struct{}{}, nil
	}
}
