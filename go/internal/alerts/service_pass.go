package alerts

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

// registerPass completes k as a periodic kind of the instance whose pass discovers what is due in every organization
// and works it with no transaction held.
func registerPass[Due, Result any](
	r *runs.Runner, k runs.Kind[struct{}, struct{}, Result],
	discover func(context.Context, db.Unscoped) (Due, error), work func(context.Context, Due) (Result, error),
) error {
	k.Level, k.StepTimeout = runs.Instance, stepTimeout
	k.External = runs.External(
		func(ctx context.Context, tx runs.Tx, _ runs.StepInput[struct{}, struct{}]) (Due, error) {
			unscoped, err := tx.Instance()
			if err != nil {
				var none Due
				return none, err
			}
			return discover(ctx, unscoped)
		},
		work,
		func(_ context.Context, _ runs.Tx, _ runs.StepInput[struct{}, struct{}], out Result) (runs.StepResult[struct{}, Result], error) {
			return runs.StepResult[struct{}, Result]{Finished: true, Result: out}, nil
		},
	)
	_, err := runs.Register(r, k)
	return err
}
