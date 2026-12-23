package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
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

// lockAdvisory takes the advisory locks of keys (see writerLocks) until the transaction ends.
func lockAdvisory(ctx context.Context, tx db.TenantTx, keys []string) error {
	return db.Wrap(New(db.Q(tx)).LockKeys(ctx, keys), "advisory locks")
}

// hiddenTraces returns the traces among traceIDs that a pending erasure request hides.
func hiddenTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]string, error) {
	hidden, err := New(db.Q(tx)).PendingErasures(ctx, PendingErasuresParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
	})
	return hidden, db.Wrap(err, "pending erasures")
}

// hiddenAuthors returns the end users whose scores a pending erasure request hides.
func hiddenAuthors(ctx context.Context, tx db.TenantTx, env db.Environment) (db.HiddenAuthors, error) {
	authors, err := db.HiddenScoreAuthors(ctx, tx, env.TenantID, env.ProjectID)
	return authors, db.Wrap(err, "score authors")
}

// holdProject holds the project of env against an erasure request until the transaction ends.
func holdProject(ctx context.Context, tx db.TenantTx, env db.Environment) error {
	return db.Wrap(New(db.Q(tx)).ShareProject(ctx, ShareProjectParams{TenantID: env.TenantID, ID: env.ProjectID}), "share project")
}

// visibleRefs returns the refs among refs of a conversation that has a turn to show.
func visibleRefs(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) ([]string, error) {
	params := VisibleConversationsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Refs: refs,
		ReceivedFrom: env.ReceivedFrom(),
	}
	visible, err := New(db.Q(tx)).VisibleConversations(ctx, params)
	return visible, db.Wrap(err, "visible conversations")
}

// hiddenConversations returns the refs among refs of the conversations that a pending erasure hides.
func hiddenConversations(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) ([]string, error) {
	hidden, err := db.HiddenScoreConversations(ctx, tx, env, refs)
	return hidden, db.Wrap(err, "hidden conversations")
}

// heldConversations returns the conversations of the users with a pending erasure.
func heldConversations(ctx context.Context, tx db.TenantTx, env db.Environment) ([]string, error) {
	held, err := db.PendingConversations(ctx, tx, env)
	if err != nil {
		return nil, fmt.Errorf("conversations under a pending erasure: %w", err)
	}
	return held, nil
}

// erasureStarted says whether an erasure that reaches the environment has begun to delete.
func erasureStarted(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	started, err := db.ErasureStarted(ctx, tx, env)
	if err != nil {
		return false, fmt.Errorf("erasure in progress: %w", err)
	}
	return started, nil
}

// windowHidden returns the hidden conversations among those with a current score created in the window.
// It is never nil, so that it can go to a query as an array.
func windowHidden(ctx context.Context, tx db.TenantTx, p HiddenWindowConversationsParams) ([]string, error) {
	refs, err := New(db.Q(tx)).HiddenWindowConversations(ctx, p)
	return append([]string{}, refs...), db.Wrap(err, "hidden conversations of the window")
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
	// ConversationRef is set, and TraceID is not, for the score of a conversation.
	ConversationRef string `json:"conversation_ref"`
}

// key is what the entry's score is unique by.
func (r batchRow) key() scoreKey {
	target := Target{TraceID: r.TraceID, SpanID: r.SpanID, ItemRef: r.ItemRef, ConversationRef: r.ConversationRef}
	return scoreKey{target, r.ConfigID, r.Source, r.Author}
}

// writeBatch makes the entries the current scores of their keys, in three statements for the scores of traces and
// three for those of conversations, whatever their number, and returns the current row of each, in order. The caller
// holds the locks of the writers.
func writeBatch(ctx context.Context, tx db.TenantTx, env db.Environment, evaluatorRunID *string,
	settings ScoringSettingsRow, rows []batchRow,
) ([]Score, error) {
	var traces, conversations []batchRow
	for _, r := range rows {
		if r.ConversationRef == "" {
			traces = append(traces, r)
		} else {
			conversations = append(conversations, r)
		}
	}
	var written []Score
	for _, part := range []struct {
		rows  []batchRow
		write func(context.Context, db.TenantTx, db.Environment, *string, ScoringSettingsRow, []byte) ([]Score, error)
	}{{traces, writeTraceScores}, {conversations, writeConversationScores}} {
		if len(part.rows) == 0 {
			continue
		}
		scores, err := json.Marshal(part.rows)
		if err != nil {
			return nil, fmt.Errorf("encode scores: %w", err)
		}
		current, err := part.write(ctx, tx, env, evaluatorRunID, settings, scores)
		if err != nil {
			return nil, err
		}
		written = append(written, current...)
	}
	byKey := make(map[scoreKey]Score, len(written))
	for _, s := range written {
		byKey[scoreKey{targetOf(s), s.ConfigID, s.Source, s.AuthorKey}] = s
	}
	if len(byKey) != len(rows) {
		return nil, fmt.Errorf("written scores: %d of %d", len(byKey), len(rows))
	}
	return slicesx.Map(rows, func(r batchRow) Score { return byKey[r.key()] }), nil
}

func writeTraceScores(ctx context.Context, tx db.TenantTx, env db.Environment, evaluatorRunID *string,
	settings ScoringSettingsRow, scores []byte,
) ([]Score, error) {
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
	return written, db.Wrap(err, "written scores")
}

// writeConversationScores is writeTraceScores for conversations, which no evaluator scores.
func writeConversationScores(ctx context.Context, tx db.TenantTx, env db.Environment, _ *string,
	settings ScoringSettingsRow, scores []byte,
) ([]Score, error) {
	q := New(db.Q(tx))
	changed := SupersedeChangedConversationScoresParams{
		Scores: scores, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		TextAfter: settings.TextAfter, StoreText: settings.StoreText,
	}
	if err := q.SupersedeChangedConversationScores(ctx, changed); err != nil {
		return nil, fmt.Errorf("supersede conversation scores: %w", err)
	}
	// The new rows and the rows to read back are named by the same entries.
	entries := InsertNewConversationScoresParams{
		Scores: scores, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	}
	if err := q.InsertNewConversationScores(ctx, entries); err != nil {
		return nil, fmt.Errorf("insert conversation scores: %w", err)
	}
	written, err := q.WrittenConversationScores(ctx, WrittenConversationScoresParams{
		Scores: entries.Scores, TenantID: entries.TenantID, ProjectID: entries.ProjectID, EnvironmentID: entries.EnvironmentID,
	})
	return written, db.Wrap(err, "written conversation scores")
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
	var replaced int64
	if ref := ptrx.Or(s.ConversationRef); ref != "" {
		replaced, err = New(db.Q(tx)).DeleteSupersededConversationScores(ctx, DeleteSupersededConversationScoresParams{
			TenantID: s.TenantID, ProjectID: s.ProjectID, EnvironmentID: s.EnvironmentID, ConversationRef: ref,
			ConfigID: s.ConfigID, Source: s.Source, AuthorKey: s.AuthorKey,
		})
	} else {
		replaced, err = New(db.Q(tx)).DeleteSupersededScores(ctx, DeleteSupersededScoresParams{
			TenantID: s.TenantID, ProjectID: s.ProjectID, EnvironmentID: s.EnvironmentID, TraceID: ptrx.Or(s.TraceID),
			SpanID: s.SpanID, ItemRef: s.ItemRef, ConfigID: s.ConfigID, Source: s.Source, AuthorKey: s.AuthorKey,
		})
	}
	return current + replaced, db.Wrap(err, "delete replaced scores")
}

// currentScoreKeys returns the keys of a page of the current scores of an environment.
func currentScoreKeys(ctx context.Context, tx db.TenantTx, p ListCurrentScoreKeysParams) ([]pageKey, error) {
	rows, err := New(db.Q(tx)).ListCurrentScoreKeys(ctx, p)
	return pageKeys(rows), db.Wrap(err, "list scores")
}

// targetScoreKeys returns the keys of a page of the scores of one trace or one conversation.
func targetScoreKeys(ctx context.Context, tx db.TenantTx, p ListTargetScoreKeysParams) ([]pageKey, error) {
	rows, err := New(db.Q(tx)).ListTargetScoreKeys(ctx, p)
	return pageKeys(rows), db.Wrap(err, "list scores of a target")
}

func pageKeys[R ListCurrentScoreKeysRow | ListTargetScoreKeysRow](rows []R) []pageKey {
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
