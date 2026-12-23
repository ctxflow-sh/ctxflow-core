package export

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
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
		hidden, err := loadHidden(ctx, tx, sc, environmentID, slicesx.Distinct(rows, func(r ScoresAfterRow) string { return ptrx.Or(r.TraceID) }))
		if err != nil {
			return err
		}
		authors, err := loadHiddenAuthors(ctx, tx, sc)
		if err != nil {
			return err
		}
		out = Page[ScoreLine, ScorePosition]{Lines: make([]ScoreLine, 0, len(rows)), Next: after, More: len(rows) == PageSize}
		for _, r := range rows {
			out.Next = ScorePosition{Conversations: after.Conversations, TraceID: ptrx.Or(r.TraceID), CreatedAt: r.CreatedAt, ID: r.ID}
			_, gone := hidden[ptrx.Or(r.TraceID)]
			if !gone && !authors.Hides(r.Source, r.AuthorKey) {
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
