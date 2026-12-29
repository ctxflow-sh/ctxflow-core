package evals

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// The reads of this file leave out what listing the scores leaves out: the scores older than the ledger retention, and
// the ones of a user whose erasure is pending.

// tracedScores is the newest current scores of one trace; truncated is true when the trace has more.
type tracedScores struct {
	scores    []Score
	truncated bool
}

// newestTraceScores returns the newest current scores of each trace that has any, by trace id, within maxRows rows and
// maxTextBytes of text per trace. With turnRefs, only those of the whole answer of one of these turns.
func newestTraceScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, byPerson *string, turnRefs []string, maxRows int32, maxTextBytes int64) (map[string]tracedScores, error) {
	params := LatestTraceScoresParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
		MaxRows: maxRows + 1, MaxTextBytes: maxTextBytes, CreatedFloor: env.ReceivedFrom(), ByPerson: byPerson,
		AnswersOnly: turnRefs != nil, TurnRefs: turnRefs,
	}
	var err error
	if params.HiddenAuthors, err = hiddenAuthors(ctx, tx, env); err != nil {
		return nil, err
	}
	rows, err := New(db.Q(tx)).LatestTraceScores(ctx, params)
	if err != nil {
		return nil, db.Wrap(err, "latest trace scores")
	}
	out := map[string]tracedScores{}
	for _, row := range rows {
		// The read is by trace: every row has one.
		id := ptrx.Or(row.Score.TraceID)
		t := out[id]
		if len(t.scores) < int(maxRows) {
			t.scores = append(t.scores, row.Score)
		}
		t.truncated = row.Found > int64(len(t.scores))
		out[id] = t
	}
	return out, nil
}

// readAnswerValues returns the current scores of the traces of these turns, without their texts.
func readAnswerValues(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, turnRefs []string) ([]AnswerScoreValuesRow, error) {
	params := AnswerScoreValuesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
		TurnRefs: turnRefs, CreatedFloor: env.ReceivedFrom(),
	}
	var err error
	if params.HiddenAuthors, err = hiddenAuthors(ctx, tx, env); err != nil {
		return nil, err
	}
	rows, err := New(db.Q(tx)).AnswerScoreValues(ctx, params)
	return rows, db.Wrap(err, "answer score values")
}

// scoredTraceIDs returns the trace id of each current score of the filter, at most maxRows of them (0: all).
func scoredTraceIDs(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, among []string, maxRows int32) ([]string, error) {
	hidden, err := hiddenAuthors(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	rows, err := New(db.Q(tx)).MatchingScoreTraces(ctx, MatchingScoreTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ConfigID: f.FieldID,
		Source: ptrx.NilIfZero(f.Source), MinValue: f.Min, MaxValue: f.Max, AmongTraces: among, MaxRows: maxRows,
		CreatedFloor: env.ReceivedFrom(), HiddenAuthors: hidden,
	})
	return rows, db.Wrap(err, "traces with a score")
}

// namesOfMembers returns the names of the users among userIDs that are members of the organization, by user id.
func namesOfMembers(ctx context.Context, tx db.TenantTx, tenantID string, userIDs []string) (map[string]string, error) {
	rows, err := New(db.Q(tx)).MemberNames(ctx, MemberNamesParams{TenantID: tenantID, UserIds: userIDs})
	if err != nil {
		return nil, db.Wrap(err, "member names")
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, nil
}
