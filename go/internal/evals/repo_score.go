package evals

import (
	"context"
	"errors"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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

// erasurePending reports whether a pending erasure request hides one of the traces.
func erasurePending(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (bool, error) {
	found, err := New(db.Q(tx)).AnyErasurePending(ctx, AnyErasurePendingParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
	})
	return found, db.Wrap(err, "pending erasure")
}

// readCurrent returns the current score of one target, field, source and author; false when there is none.
func readCurrent(ctx context.Context, tx db.TenantTx, p CurrentScoreParams) (Score, bool, error) {
	row, err := New(db.Q(tx)).CurrentScore(ctx, p)
	if errors.Is(err, db.ErrNoRows) {
		return Score{}, false, nil
	}
	return row, err == nil, db.Wrap(err, "current score")
}

// markSuperseded marks a current score as replaced.
func markSuperseded(ctx context.Context, tx db.TenantTx, env db.Environment, id string) error {
	err := New(db.Q(tx)).SupersedeScore(ctx, SupersedeScoreParams{TenantID: env.TenantID, ProjectID: env.ProjectID, ID: id})
	return db.Wrap(err, "supersede score")
}

// addScore inserts a current score.
func addScore(ctx context.Context, tx db.TenantTx, p InsertScoreParams) (Score, error) {
	row, err := New(db.Q(tx)).InsertScore(ctx, p)
	return row, db.Wrap(err, "insert score")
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

// currentScores returns a page of the current scores of an environment.
func currentScores(ctx context.Context, tx db.TenantTx, p ListCurrentScoresParams) ([]Score, error) {
	rows, err := New(db.Q(tx)).ListCurrentScores(ctx, p)
	return rows, db.Wrap(err, "list scores")
}

// traceScores returns the current scores of one trace; with history, the replaced ones too.
func traceScores(ctx context.Context, tx db.TenantTx, p ListTraceScoresParams, history bool) ([]Score, error) {
	rows, err := New(db.Q(tx)).ListTraceScores(ctx, p)
	if err != nil || !history {
		return rows, db.Wrap(err, "list trace scores")
	}
	p.Superseded = true
	replaced, err := New(db.Q(tx)).ListTraceScores(ctx, p)
	return append(rows, replaced...), db.Wrap(err, "list replaced scores")
}

// readDays returns the count and sum of the current scores per field, source and day.
func readDays(ctx context.Context, tx db.TenantTx, p ScoreDaysParams) ([]ScoreDaysRow, error) {
	rows, err := New(db.Q(tx)).ScoreDays(ctx, p)
	return rows, db.Wrap(err, "score summary")
}
