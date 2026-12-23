package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// SelectionSteps is what the selection steps of the range received and left out, by step and reason, highest discard
// rate first, paged by offset at one instant. It is unavailable when the range has no step.
func (s *Service) SelectionSteps(ctx context.Context, c tenant.Context, environmentID string, r Range, p Page) (out SelectionSteps, err error) {
	offset, asOf, err := s.offsetPosition(p.Cursor)
	if err != nil {
		return out, err
	}
	window := Range{From: r.From.Truncate(time.Millisecond), To: r.To.Truncate(time.Millisecond), Defaulted: r.Defaulted}
	var rows []SelectionStepRow
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out.EnvironmentID = env.EnvironmentID
		rows, err = loadSelectionSteps(ctx, tx, env, window.From, window.To, asOf, offset, p.Limit+1)
		return err
	})
	if err != nil {
		return out, err
	}
	out.Range = windowRange(&window.From, &window.To, window.Defaulted)
	out.Result = selectionStepsFigure(rows, p.Limit, offset, asOf)
	return out, nil
}

// selectionStepsFigure is the page of the rows read, one more than limit when a page follows.
func selectionStepsFigure(rows []SelectionStepRow, limit, offset int, asOf time.Time) Figure[SelectionStepList] {
	if len(rows) == 0 && offset == 0 {
		return unavailable[SelectionStepList](noteNoSelectionSteps, nil, nil)
	}
	return available(SelectionStepList{Items: rows[:min(len(rows), limit)], NextCursor: nextOffsetCursor(len(rows), limit, offset, asOf)})
}
