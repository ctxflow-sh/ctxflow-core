package export

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// firstScoreID is below every score id: with the empty trace id it is the position before the first score.
const firstScoreID = "00000000-0000-0000-0000-000000000000"

// loadNow is the clock of the database.
func loadNow(ctx context.Context, tx db.TenantTx) (time.Time, error) {
	now, err := New(db.Q(tx)).DatabaseNow(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the time: %w", err)
	}
	return now.Time, nil
}

// loadScoreFields is the score fields of the project, the archived ones too.
func loadScoreFields(ctx context.Context, tx db.TenantTx, sc scope) ([]ScoreFieldLine, error) {
	rows, err := New(db.Q(tx)).ListScoreFields(ctx, ListScoreFieldsParams{TenantID: sc.tenantID, ProjectID: sc.projectID})
	if err != nil {
		return nil, fmt.Errorf("list score fields: %w", err)
	}
	out := make([]ScoreFieldLine, len(rows))
	for i, r := range rows {
		out[i] = ScoreFieldLine{
			Type: "score_field", ID: r.ID, Name: r.Name, ValueType: r.ValueType, AppliesTo: r.AppliesTo, Description: r.Description,
			Position: r.Position, Annotatable: r.Annotatable, CreatedBy: r.CreatedBy, CreatedAt: wire.ISO(r.CreatedAt),
			ArchivedAt: wire.ISOPtr(r.ArchivedAt),
		}
	}
	return out, nil
}

// loadHiddenAuthors is the end users whose scores a pending erasure hides.
func loadHiddenAuthors(ctx context.Context, tx db.TenantTx, sc scope) (db.HiddenAuthors, error) {
	authors, err := db.HiddenScoreAuthors(ctx, tx, sc.tenantID, sc.projectID)
	if err != nil {
		return nil, fmt.Errorf("read score authors: %w", err)
	}
	return authors, nil
}

// readScores is the next page of scores of an environment after `after`, created up to `cut`, from the retention floor:
// those of traces, then those of conversations.
func readScores(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, after ScorePosition, cut, from time.Time) ([]ScoresAfterRow, error) {
	if after.ID == "" {
		after.ID = firstScoreID
	}
	if !after.Conversations {
		rows, err := New(db.Q(tx)).ScoresAfter(ctx, ScoresAfterParams{
			TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID,
			AfterTrace: after.TraceID, AfterAt: after.CreatedAt, AfterID: after.ID,
			ReceivedFrom: from, Cut: cut, RowLimit: PageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("read scores: %w", err)
		}
		return rows, nil
	}
	rows, err := New(db.Q(tx)).ConversationScoresAfter(ctx, ConversationScoresAfterParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID,
		AfterAt: after.CreatedAt, AfterID: after.ID, ReceivedFrom: from, Cut: cut, RowLimit: PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("read conversation scores: %w", err)
	}
	return slicesx.Map(rows, func(r ConversationScoresAfterRow) ScoresAfterRow { return ScoresAfterRow(r) }), nil
}
