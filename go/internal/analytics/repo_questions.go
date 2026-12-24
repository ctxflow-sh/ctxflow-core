package analytics

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// turnQuestionRows reads the input rows of the turn span of each of these turns, by trace.
func (s textScope) turnQuestionRows(ctx context.Context, tx db.TenantTx, turns []TurnView) (map[string][]questionRow, error) {
	wanted := make([]ownQuestionSpans, len(turns))
	for i, t := range turns {
		wanted[i] = ownQuestionSpans{TraceID: t.TraceID, SpanIDs: []string{t.SpanID}}
	}
	return s.questionRows(ctx, tx, wanted, ingest.OmittedTextKey)
}

// ownQuestionRows reads the input rows of the first of the turn's own spans of each of these traces that has one, by trace.
func (s textScope) ownQuestionRows(ctx context.Context, tx db.TenantTx, own []ownQuestionSpans) (map[string][]questionRow, error) {
	return s.questionRows(ctx, tx, own, "")
}

// questionRows reads the rows of each trace a question comes from, among the spans wanted, by trace. omitted is the key
// of the omitted marker that counts as an input, if any.
func (s textScope) questionRows(ctx context.Context, tx db.TenantTx, spans []ownQuestionSpans, omitted string) (map[string][]questionRow, error) {
	wanted, err := wantedJSON(spans)
	if err != nil {
		return nil, err
	}
	keys, patterns, eventKeys := roleKeys(semconv.TextInput)
	rows, err := New(db.Q(tx)).QuestionRows(ctx, QuestionRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID,
		Wanted: wanted, Floor: s.env.ReceivedFrom(), Keys: keys, KeyPattern: patterns[0], EventKeys: eventKeys,
		OmittedKey: omitted, MaxChars: questionReadChars, RowLimit: fallbackRows,
	})
	if err != nil {
		return nil, fmt.Errorf("question rows: %w", err)
	}
	out := map[string][]questionRow{}
	for _, r := range rows {
		out[r.TraceID] = append(out[r.TraceID], questionRow{textRow: textRowOf(TextFallbackRowsRow(r)), Value: r.Value})
	}
	return out, nil
}
