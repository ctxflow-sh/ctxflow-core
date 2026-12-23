package analytics

import (
	"context"
	"fmt"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// turnQuestionRows reads the input row of the turn span of each of these turns, by trace.
func (s textScope) turnQuestionRows(ctx context.Context, tx db.TenantTx, turns []TurnView) (map[string][]questionRow, error) {
	wanted := make([]ownQuestionSpans, len(turns))
	for i, t := range turns {
		wanted[i] = ownQuestionSpans{TraceID: t.TraceID, SpanIDs: []string{t.SpanID}}
	}
	return s.questionRows(ctx, tx, wanted, append(slices.Clone(semconv.TextKeys(semconv.TextInput)), ingest.OmittedTextKey))
}

// ownQuestionRows reads the first input row of the turn's own spans of each of these traces, by trace.
func (s textScope) ownQuestionRows(ctx context.Context, tx db.TenantTx, own []ownQuestionSpans) (map[string][]questionRow, error) {
	return s.questionRows(ctx, tx, own, semconv.TextKeys(semconv.TextInput))
}

// questionRows reads the one row of each trace a question comes from, among the spans wanted and the keys, by trace.
func (s textScope) questionRows(ctx context.Context, tx db.TenantTx, spans []ownQuestionSpans, keys []string) (map[string][]questionRow, error) {
	wanted, err := wantedJSON(spans)
	if err != nil {
		return nil, err
	}
	rows, err := New(db.Q(tx)).QuestionRows(ctx, QuestionRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID,
		Wanted: wanted, Floor: s.env.ReceivedFrom(), Keys: keys, MaxChars: questionReadChars,
	})
	if err != nil {
		return nil, fmt.Errorf("question rows: %w", err)
	}
	out := map[string][]questionRow{}
	for _, r := range rows {
		out[r.TraceID] = append(out[r.TraceID], questionRow(r))
	}
	return out, nil
}
