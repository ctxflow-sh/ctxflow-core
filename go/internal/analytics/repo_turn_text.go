package analytics

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// textScope is what every text read of a turn shares: the trace and the retention bounds.
type textScope struct {
	env      db.Environment
	traceID  string
	liveFrom time.Time
}

// loadTextSettings reads the "Store text" switch, the retention days and the start of the live text of the project (by
// the database clock); ok is false when the project is gone.
func loadTextSettings(ctx context.Context, tx db.TenantTx, env db.Environment) (storeText bool, days int, liveFrom time.Time, ok bool, err error) {
	r, err := New(db.Q(tx)).ProjectTextSettings(ctx, ProjectTextSettingsParams{TenantID: env.TenantID, ProjectID: env.ProjectID})
	if errors.Is(err, db.ErrNoRows) {
		return false, 0, time.Time{}, false, nil
	}
	if err != nil {
		return false, 0, time.Time{}, false, fmt.Errorf("text settings: %w", err)
	}
	return r.StoreText, int(r.RetentionDays), r.LiveFrom, true, nil
}

func (s textScope) rowsBySpan(ctx context.Context, tx db.TenantTx, spanIDs, keys, keyPatterns, eventKeys []string) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextRowsBySpan(ctx, TextRowsBySpanParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceID: s.traceID,
		SpanIds: spanIDs, Floor: s.env.ReceivedFrom(), Keys: keys, KeyPatterns: keyPatterns, EventKeys: eventKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("text rows: %w", err)
	}
	out := make([]textRow, len(rows))
	for i, r := range rows {
		out[i] = textRow(r)
	}
	return out, nil
}

func (s textScope) rowsByPair(ctx context.Context, tx db.TenantTx, seqs []int64, pairs []string, limit int) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextRowsByPair(ctx, TextRowsByPairParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceID: s.traceID,
		Floor: s.env.ReceivedFrom(), Seqs: seqs, Pairs: pairs, RowLimit: wire.Int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("item text rows: %w", err)
	}
	out := make([]textRow, len(rows))
	for i, r := range rows {
		out[i] = textRow(r)
	}
	return out, nil
}

func (s textScope) markers(ctx context.Context, tx db.TenantTx, seqs []int64, key string) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextOmittedMarkers(ctx, TextOmittedMarkersParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceID: s.traceID,
		Seqs: seqs, OmittedKey: key, Floor: s.env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("text markers: %w", err)
	}
	out := make([]textRow, len(rows))
	for i, r := range rows {
		out[i] = textRow(r)
	}
	return out, nil
}

func (s textScope) fallback(ctx context.Context, tx db.TenantTx, spanIDs []string, role semconv.TextRole, first bool) ([]textRow, error) {
	keys, patterns, eventKeys := roleKeys(role)
	rows, err := New(db.Q(tx)).TextFallbackRows(ctx, TextFallbackRowsParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceID: s.traceID,
		SpanIds: spanIDs, Floor: s.env.ReceivedFrom(), Keys: keys, KeyPattern: patterns[0], EventKeys: eventKeys, First: first, RowLimit: fallbackRows,
	})
	if err != nil {
		return nil, fmt.Errorf("text fallback rows: %w", err)
	}
	out := make([]textRow, len(rows))
	for i, r := range rows {
		out[i] = textRow(r)
	}
	return out, nil
}

func (s textScope) values(ctx context.Context, tx db.TenantTx, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).TextValues(ctx, TextValuesParams{
		TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Ids: ids, LiveFrom: s.liveFrom,
		Floor: s.env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("text values: %w", err)
	}
	for _, r := range rows {
		out[r.ID] = r.Value
	}
	return out, nil
}
