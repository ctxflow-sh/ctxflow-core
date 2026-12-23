package analytics

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// questionRows reads the input rows of some spans of some traces, by trace and then start.
func (s textScope) questionRows(ctx context.Context, tx db.TenantTx, traceIDs, spanIDs []string) (map[string][]questionRow, error) {
	rows, err := New(db.Q(tx)).QuestionRows(ctx, QuestionRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID,
		TraceIds: traceIDs, SpanIds: spanIDs, Floor: s.env.ReceivedFrom(), Keys: append([]string{ingest.OmittedTextKey}, inputKeys...),
		MaxChars: questionReadChars,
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
