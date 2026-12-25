// Package lookup turns the result of a single-row query into a value, a miss or a failure.
package lookup

import (
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Or returns v, or miss when the query found no row. Any other error is wrapped with what.
func Or[T any](v T, err error, what string, miss error) (T, error) {
	if errors.Is(err, db.ErrNoRows) {
		return v, miss
	}
	if err != nil {
		return v, fmt.Errorf("%s: %w", what, err)
	}
	return v, nil
}

// Found turns "no row" into false, so a caller tells a miss from a failure. Any other error is wrapped with what.
func Found[T any](v T, err error, what string) (T, bool, error) {
	if errors.Is(err, db.ErrNoRows) {
		var zero T
		return zero, false, nil
	}
	if err != nil {
		var zero T
		return zero, false, fmt.Errorf("%s: %w", what, err)
	}
	return v, true, nil
}

// Need turns the result of Found into its value, or into the refusal miss when it found nothing.
func Need[T any](miss error) func(T, bool, error) (T, error) {
	return func(v T, ok bool, err error) (T, error) {
		if err == nil && !ok {
			err = miss
		}
		return v, err
	}
}

// Affected turns a write that changed no row into miss. Any other error is wrapped with what.
func Affected(rows int64, err error, what string, miss error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if rows == 0 {
		return miss
	}
	return nil
}
