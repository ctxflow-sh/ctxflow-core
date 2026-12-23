package export

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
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

// loadHiddenConversations is the conversations of a page of scores that have no turn to show.
func loadHiddenConversations(ctx context.Context, tx db.TenantTx, env db.Environment, rows []ScoresAfterRow) ([]string, error) {
	refs := slicesx.Distinct(rows, func(r ScoresAfterRow) string { return ptrx.Or(r.ConversationRef) })
	// The scores of traces have no conversation.
	refs = slices.DeleteFunc(refs, func(ref string) bool { return ref == "" })
	hidden, err := db.HiddenScoreConversations(ctx, tx, env, refs)
	if err != nil {
		return nil, fmt.Errorf("read hidden conversations: %w", err)
	}
	return hidden, nil
}

// readScores is the next page of scores of an environment after `after`, created up to `cut`: those of traces, from the
// retention floor, then those of conversations, which show while they have a turn.
func readScores(ctx context.Context, tx db.TenantTx, sc scope, environmentID string, after ScorePosition, cut, from time.Time) ([]ScoresAfterRow, error) {
	if after.ID == "" {
		after.ID = firstScoreID
	}
	rows, err := New(db.Q(tx)).ScoresAfter(ctx, ScoresAfterParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: environmentID, Conversations: after.Conversations,
		AfterRef: after.Ref, AfterAt: after.CreatedAt, AfterID: after.ID,
		ReceivedFrom: from, Cut: cut, RowLimit: PageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("read scores: %w", err)
	}
	return rows, nil
}

// hiddenScores is what a page of scores leaves out: what a pending end-user erasure hides, and the scores of the
// conversations with no turn left.
type hiddenScores struct {
	traces        map[string]time.Time
	authors       db.HiddenAuthors
	conversations []string
}

func (h hiddenScores) hides(r ScoresAfterRow) bool {
	_, gone := h.traces[ptrx.Or(r.TraceID)]
	return gone || slices.Contains(h.conversations, ptrx.Or(r.ConversationRef)) || h.authors.Hides(r.Source, r.AuthorKey)
}

func loadHiddenScores(ctx context.Context, tx db.TenantTx, sc scope, env db.Environment, rows []ScoresAfterRow) (hiddenScores, error) {
	var out hiddenScores
	var err error
	traces := slicesx.Distinct(rows, func(r ScoresAfterRow) string { return ptrx.Or(r.TraceID) })
	if out.traces, err = loadHidden(ctx, tx, sc, env.EnvironmentID, traces); err != nil {
		return hiddenScores{}, err
	}
	if out.authors, err = loadHiddenAuthors(ctx, tx, sc); err != nil {
		return hiddenScores{}, err
	}
	out.conversations, err = loadHiddenConversations(ctx, tx, env, rows)
	return out, err
}
