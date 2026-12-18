package db

import (
	"context"
	"fmt"
)

// Queried runs one generated query with its argument and, on failure, wraps the error with what the query was for.
func Queried[P, R any](ctx context.Context, what string, query func(context.Context, P) (R, error), arg P) (R, error) {
	r, err := query(ctx, arg)
	if err != nil {
		var zero R
		return zero, fmt.Errorf("%s: %w", what, err)
	}
	return r, nil
}
