package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// loadSettings returns the text rules of the project and the clock of the database.
func loadSettings(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (ScoringSettingsRow, error) {
	row, err := New(db.Q(tx)).ScoringSettings(ctx, ScoringSettingsParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return ScoringSettingsRow{}, apierr.NewNotFound(projectNotFoundMessage)
	}
	return row, db.Wrap(err, "scoring settings")
}

// lockTraces takes the writer locks of keys (see writerLocks) until the transaction ends.
func lockTraces(ctx context.Context, tx db.TenantTx, keys []string) error {
	return db.Wrap(New(db.Q(tx)).LockKeys(ctx, keys), "lock scores")
}

// hiddenTraces returns the traces among traceIDs that a pending erasure request hides.
func hiddenTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]string, error) {
	hidden, err := New(db.Q(tx)).PendingErasures(ctx, PendingErasuresParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
	})
	return hidden, db.Wrap(err, "pending erasures")
}

// hiddenAuthors returns the end users whose own scores a pending erasure request hides. It is never nil: a nil slice
// is sent as NULL, which hides every end-user score.
func hiddenAuthors(ctx context.Context, tx db.TenantTx, env db.Environment) ([]string, error) {
	authors, err := New(db.Q(tx)).PendingAuthors(ctx, PendingAuthorsParams{TenantID: env.TenantID, ProjectID: env.ProjectID})
	return append([]string{}, authors...), db.Wrap(err, "pending erasure users")
}

// batchRow is one entry of a write as the batch statements read it.
type batchRow struct {
	ID        string   `json:"id"`
	TraceID   string   `json:"trace_id"`
	SpanID    string   `json:"span_id"`
	ItemRef   string   `json:"item_ref"`
	ConfigID  string   `json:"config_id"`
	ValueNum  *float64 `json:"value_num"`
	ValueText *string  `json:"value_text"`
	Comment   *string  `json:"comment"`
	Source    string   `json:"source"`
	Author    string   `json:"author_key"`
}

// key is what the entry's score is unique by.
func (r batchRow) key() scoreKey {
	return scoreKey{Target{r.TraceID, r.SpanID, r.ItemRef}, r.ConfigID, r.Source, r.Author}
}

// writeBatch makes the entries the current scores of their keys, in three statements whatever the size of the batch,
// and returns the current row of each, in order. The caller holds the locks of the writers.
func writeBatch(ctx context.Context, tx db.TenantTx, env db.Environment, evaluatorRunID *string,
	settings ScoringSettingsRow, rows []batchRow,
) ([]Score, error) {
	scores, err := json.Marshal(rows)
	if err != nil {
		return nil, fmt.Errorf("encode scores: %w", err)
	}
	q := New(db.Q(tx))
	if err := q.SupersedeChangedScores(ctx, SupersedeChangedScoresParams{
		Scores: scores, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		TextAfter: settings.TextAfter, StoreText: settings.StoreText,
	}); err != nil {
		return nil, fmt.Errorf("supersede scores: %w", err)
	}
	if err := q.InsertNewScores(ctx, InsertNewScoresParams{
		Scores: scores, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		EvaluatorRunID: evaluatorRunID,
	}); err != nil {
		return nil, fmt.Errorf("insert scores: %w", err)
	}
	written, err := q.WrittenScores(ctx, WrittenScoresParams{
		Scores: scores, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if err != nil {
		return nil, fmt.Errorf("written scores: %w", err)
	}
	byKey := make(map[scoreKey]Score, len(written))
	for _, s := range written {
		byKey[scoreKey{Target{s.TraceID, s.SpanID, s.ItemRef}, s.ConfigID, s.Source, s.AuthorKey}] = s
	}
	if len(byKey) != len(rows) {
		return nil, fmt.Errorf("written scores: %d of %d", len(byKey), len(rows))
	}
	return slicesx.Map(rows, func(r batchRow) Score { return byKey[r.key()] }), nil
}

// findScore returns a current score of the environment, or a NOT_FOUND domain error.
func findScore(ctx context.Context, tx db.TenantTx, env db.Environment, id string) (Score, error) {
	row, err := New(db.Q(tx)).ScoreByID(ctx, ScoreByIDParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ID: id,
	})
	if errors.Is(err, db.ErrNoRows) {
		return Score{}, apierr.NewNotFound(scoreNotFoundMessage)
	}
	return row, db.Wrap(err, "get score")
}

// deleteVersions deletes the current score of the key of s and the versions it replaced; it returns the rows deleted.
func deleteVersions(ctx context.Context, tx db.TenantTx, s Score) (int64, error) {
	current, err := New(db.Q(tx)).DeleteCurrentScore(ctx, DeleteCurrentScoreParams{TenantID: s.TenantID, ProjectID: s.ProjectID, ID: s.ID})
	if err != nil {
		return 0, db.Wrap(err, "delete score")
	}
	replaced, err := New(db.Q(tx)).DeleteSupersededScores(ctx, DeleteSupersededScoresParams{
		TenantID: s.TenantID, ProjectID: s.ProjectID, EnvironmentID: s.EnvironmentID, TraceID: s.TraceID, SpanID: s.SpanID,
		ItemRef: s.ItemRef, ConfigID: s.ConfigID, Source: s.Source, AuthorKey: s.AuthorKey,
	})
	return current + replaced, db.Wrap(err, "delete replaced scores")
}

// currentScoreKeys returns the keys of a page of the current scores of an environment.
func currentScoreKeys(ctx context.Context, tx db.TenantTx, p ListCurrentScoreKeysParams) ([]pageKey, error) {
	rows, err := New(db.Q(tx)).ListCurrentScoreKeys(ctx, p)
	return pageKeys(rows), db.Wrap(err, "list scores")
}

// traceScoreKeys returns the keys of a page of the scores of one trace.
func traceScoreKeys(ctx context.Context, tx db.TenantTx, p ListTraceScoreKeysParams) ([]pageKey, error) {
	rows, err := New(db.Q(tx)).ListTraceScoreKeys(ctx, p)
	return pageKeys(rows), db.Wrap(err, "list trace scores")
}

func pageKeys[R ListCurrentScoreKeysRow | ListTraceScoreKeysRow](rows []R) []pageKey {
	return slicesx.Map(rows, func(r R) pageKey { return pageKey(r) })
}

// pageScores returns the scores of the ids, newest first.
func pageScores(ctx context.Context, tx db.TenantTx, env db.Environment, ids []string) ([]Score, error) {
	rows, err := New(db.Q(tx)).ScoresByID(ctx, ScoresByIDParams{TenantID: env.TenantID, ProjectID: env.ProjectID, Ids: ids})
	return rows, db.Wrap(err, "read scores")
}

// readDays returns the count and sum of the current scores per field, source and day.
func readDays(ctx context.Context, tx db.TenantTx, p ScoreDaysParams) ([]ScoreDaysRow, error) {
	rows, err := New(db.Q(tx)).ScoreDays(ctx, p)
	return rows, db.Wrap(err, "score summary")
}
