package export

import (
	"cmp"
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Scores is the next page of scores of an environment after the position `after`, created up to the cut and from the
// retention floor, the replaced versions too. A pending end-user erasure hides the scores of its traces and the ones the
// user gave: they are left out.
func (s *Service) Scores(ctx context.Context, c tenant.Context, projectID, environmentID string,
	after ScorePosition, cut time.Time,
) (Page[ScoreLine, ScorePosition], error) {
	var out Page[ScoreLine, ScorePosition]
	err := s.page(ctx, c, projectID, environmentID, func(tx db.TenantTx, sc scope, env db.Environment) error {
		rows, err := readScores(ctx, tx, sc, environmentID, after, cut, env.ReceivedFrom())
		if err != nil {
			return err
		}
		hidden, err := loadHiddenScores(ctx, tx, sc, environmentID, rows)
		if err != nil {
			return err
		}
		out = Page[ScoreLine, ScorePosition]{Lines: make([]ScoreLine, 0, len(rows)), Next: after, More: len(rows) == PageSize}
		for _, r := range rows {
			out.Next = ScorePosition{
				Conversations: after.Conversations, Ref: cmp.Or(ptrx.Or(r.TraceID), ptrx.Or(r.ConversationRef)),
				CreatedAt: r.CreatedAt, ID: r.ID,
			}
			if !hidden.hides(r) {
				out.Lines = append(out.Lines, scoreLine(r, cut))
			}
		}
		// The scores of the conversations follow those of the traces.
		if !out.More && !after.Conversations {
			out.Next, out.More = ScorePosition{Conversations: true}, true
		}
		return nil
	})
	return out, err
}
