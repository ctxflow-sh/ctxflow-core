package evals

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// newestTraceScores returns the newest current scores of one trace, within maxRows rows and maxTextBytes of text;
// truncated is true when the trace has more.
func newestTraceScores(ctx context.Context, tx db.TenantTx, env db.Environment, traceID string, maxRows int32, maxTextBytes int64) (scores []Score, truncated bool, err error) {
	rows, err := New(db.Q(tx)).LatestTraceScores(ctx, LatestTraceScoresParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceID: traceID,
		MaxRows: maxRows + 1, MaxTextBytes: maxTextBytes,
	})
	if err != nil || len(rows) == 0 {
		return nil, false, db.Wrap(err, "latest trace scores")
	}
	kept := min(len(rows), int(maxRows))
	scores = make([]Score, kept)
	for i := range scores {
		scores[i] = rows[i].Score
	}
	return scores, rows[0].Found > int64(kept), nil
}

// scoredTraceIDs returns the trace id of each current score of the filter, at most maxRows of them (0: all).
func scoredTraceIDs(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, among []string, maxRows int32) ([]string, error) {
	rows, err := New(db.Q(tx)).MatchingScoreTraces(ctx, MatchingScoreTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ConfigID: f.FieldID,
		Source: ptrx.NilIfZero(f.Source), MinValue: f.Min, MaxValue: f.Max, AmongTraces: among, MaxRows: maxRows,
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
