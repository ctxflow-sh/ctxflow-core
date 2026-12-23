package analytics

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// turnQuestionRows reads the input rows of the turn span of each of these turns, by trace.
func (s textScope) turnQuestionRows(ctx context.Context, tx db.TenantTx, turns []TurnView) (map[string][]questionRow, error) {
	traceIDs, spanIDs := make([]string, len(turns)), make([]string, len(turns))
	for i, t := range turns {
		traceIDs[i], spanIDs[i] = t.TraceID, t.SpanID
	}
	rows, err := New(db.Q(tx)).QuestionRows(ctx, QuestionRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID,
		TraceIds: traceIDs, SpanIds: spanIDs, Floor: s.env.ReceivedFrom(), Keys: append([]string{ingest.OmittedTextKey}, inputKeys...),
		MaxChars: questionReadChars,
	})
	if err != nil {
		return nil, fmt.Errorf("question rows: %w", err)
	}
	return questionRowsByTrace(rows), nil
}

// ownQuestionRows reads the first input rows of the turn's own spans of each of these traces, by trace.
func (s textScope) ownQuestionRows(ctx context.Context, tx db.TenantTx, own []ownQuestionSpans) (map[string][]questionRow, error) {
	wanted, err := json.Marshal(own)
	if err != nil {
		return nil, fmt.Errorf("own question spans: %w", err)
	}
	rows, err := New(db.Q(tx)).OwnQuestionRows(ctx, OwnQuestionRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID,
		Wanted: wanted, Floor: s.env.ReceivedFrom(), Keys: inputKeys, MaxChars: questionReadChars, RowLimit: fallbackRows,
	})
	if err != nil {
		return nil, fmt.Errorf("own question rows: %w", err)
	}
	return questionRowsByTrace(rows), nil
}

// questionRowsByTrace groups the rows of either read by trace, keeping their order.
func questionRowsByTrace[R QuestionRowsRow | OwnQuestionRowsRow](rows []R) map[string][]questionRow {
	out := map[string][]questionRow{}
	for _, r := range rows {
		row := questionRow(r)
		out[row.TraceID] = append(out[row.TraceID], row)
	}
	return out
}
