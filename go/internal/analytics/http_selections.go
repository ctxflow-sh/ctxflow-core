package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// SelectionStepsBody is the response of the selection steps view.
type SelectionStepsBody struct {
	EnvironmentID string                        `json:"environmentId"`
	Range         AppliedRange                  `json:"range"`
	Result        FigureBody[SelectionStepList] `json:"result"`
}

type selectionStepsOutput struct{ Body SelectionStepsBody }

func registerSelections(a *api.API, svc *Service) {
	registerRead(a, dataTag, "getSelectionSteps", "data/selections", "What the selection steps of a range left out",
		"One row per selection step (a rerank or a select) and reason: calls, items received, items discarded and the discard rate, highest rate first, then most received. "+
			"Only what the calls declared, nothing is inferred. A step is named as the turn view names it. A call sent again counts once. "+
			"Failed calls are counted apart in `failedCalls` and nowhere else. Calls that did not report what they received, or an incomplete list of it (`callsWithoutInput`), or what they kept "+
			"(`callsWithoutOutput`) count in `calls` but not in received, discarded or rate. An item with neither an id nor a text hash is not counted. Paginated with a cursor. Without steps in the range the figure is `unavailable`. "+
			"The range uses the time each call was received. Without `from` and `to` the window is the last 24 hours; at most 30 days apart.", true,
		func(ctx context.Context, t guard.Tenant, in *sourcesInput) (*selectionStepsOutput, error) {
			if err := svc.cappedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.SelectionSteps(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.page())
			if v := out.Result.Value; v != nil {
				v.NextCursor = in.nextCursor(v.NextCursor)
			}
			return &selectionStepsOutput{Body: SelectionStepsBody{EnvironmentID: out.EnvironmentID, Range: out.Range, Result: figureBody(out.Result)}}, err
		})
}
