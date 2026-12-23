package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// textScope is what every text read of turns shares: the environment and the retention bounds.
type textScope struct {
	env      db.Environment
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

func (s textScope) rowsBySpan(ctx context.Context, tx db.TenantTx, traceIDs, spanIDs, keys, patterns, eventKeys []string) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextRowsBySpan(ctx, TextRowsBySpanParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceIds: traceIDs,
		SpanIds: spanIDs, Floor: s.env.ReceivedFrom(), Keys: keys, KeyPatterns: patterns, EventKeys: eventKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("text rows: %w", err)
	}
	return textRowsOf(rows), nil
}

func (s textScope) rowsByPair(ctx context.Context, tx db.TenantTx, traceIDs []string, seqs []int64, pairs []string, limit int) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextRowsByPair(ctx, TextRowsByPairParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceIds: traceIDs,
		Floor: s.env.ReceivedFrom(), Seqs: seqs, Pairs: pairs, RowLimit: wire.Int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("item text rows: %w", err)
	}
	return textRowsOf(rows), nil
}

func (s textScope) markers(ctx context.Context, tx db.TenantTx, traceIDs []string, seqs []int64, key string) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextOmittedMarkers(ctx, TextOmittedMarkersParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceIds: traceIDs,
		Seqs: seqs, OmittedKey: key, Floor: s.env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("text markers: %w", err)
	}
	return textRowsOf(rows), nil
}

// textRowsOf is the rows of a text read, as text rows.
func textRowsOf[R TextRowsBySpanRow | TextRowsByPairRow | TextOmittedMarkersRow](rows []R) []textRow {
	out := make([]textRow, len(rows))
	for i, r := range rows {
		out[i] = textRow(r)
	}
	return out
}

// turnRows is the rows of a read made for many turns at once, by turn ref.
type turnRows map[string][]textRow

// turnRowsOf is the rows read for many turns, by turn ref.
func turnRowsOf(rows []TextFallbackRowsRow) turnRows {
	out := turnRows{}
	for _, r := range rows {
		out[r.Turn] = append(out[r.Turn], textRowOf(r))
	}
	return out
}

// textRowOf is the row of a text that a read returned.
func textRowOf(r TextFallbackRowsRow) textRow {
	return textRow{
		ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position, Key: r.Key,
		Bytes: r.Bytes, Truncated: r.Truncated, ReceivedAt: r.ReceivedAt, OmittedKeys: r.OmittedKeys, Live: r.Live, Expired: r.Expired,
	}
}

// wantedJSON is the spans a read asks for, as the JSON list its query takes.
func wantedJSON(wanted any) ([]byte, error) {
	spans, err := json.Marshal(wanted)
	if err != nil {
		return nil, fmt.Errorf("wanted spans: %w", err)
	}
	return spans, nil
}

// readTurnRows reads rows for the turns wanted with one of the queries that take them as a JSON list, by turn ref.
func readTurnRows(wanted []turnSpans, read func(spans []byte) ([]TextFallbackRowsRow, error)) (turnRows, error) {
	if len(wanted) == 0 {
		return turnRows{}, nil
	}
	spans, err := wantedJSON(wanted)
	if err != nil {
		return nil, err
	}
	rows, err := read(spans)
	if err != nil {
		return nil, fmt.Errorf("turn text rows: %w", err)
	}
	return turnRowsOf(rows), nil
}

// fallback reads, for each turn wanted, the rows of one role of its own spans, by turn ref: those of the latest copy of
// the span that starts first (or last) among the ones that have a text of the role.
func (s textScope) fallback(ctx context.Context, tx db.TenantTx, wanted []turnSpans, role semconv.TextRole, first bool) (turnRows, error) {
	return readTurnRows(wanted, func(spans []byte) ([]TextFallbackRowsRow, error) {
		return New(db.Q(tx)).TextFallbackRows(ctx, TextFallbackRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: semconv.TextKeys(role), KeyPattern: semconv.IndexedMessageKeyPattern(role),
			EventKeys: semconv.EventTextKeys(role), First: first, RowLimit: fallbackRows,
		})
	})
}

// thinkingRows reads, for each turn wanted, the rows of keys (span) and eventKeys (event) of its spans whose live value is or names reasoning.
func (s textScope) thinkingRows(ctx context.Context, tx db.TenantTx, wanted []turnSpans, keys, eventKeys []string) (turnRows, error) {
	return readTurnRows(wanted, func(spans []byte) ([]TextFallbackRowsRow, error) {
		rows, err := New(db.Q(tx)).ThinkingRows(ctx, ThinkingRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: keys, EventKeys: eventKeys, RowLimit: thinkingRowLimit,
		})
		converted := make([]TextFallbackRowsRow, len(rows))
		for i, r := range rows {
			converted[i] = TextFallbackRowsRow(r)
		}
		return converted, err
	})
}

// values reads the values of these rows, each cut to its limit (see TextValues), and the bytes a reader sends of each;
// with sizesOnly no value is read out.
func (s textScope) values(ctx context.Context, tx db.TenantTx, ids []int64, limits map[int64]int, sizesOnly bool) (texts map[int64]string, sizes map[int64]int, err error) {
	texts, sizes = map[int64]string{}, map[int64]int{}
	if len(ids) == 0 {
		return texts, sizes, nil
	}
	cuts := map[string]int{}
	for id, limit := range limits {
		cuts[strconv.FormatInt(id, 10)] = limit
	}
	encoded, err := json.Marshal(cuts)
	if err != nil {
		return nil, nil, fmt.Errorf("text limits: %w", err)
	}
	rows, err := New(db.Q(tx)).TextValues(ctx, TextValuesParams{
		TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Ids: ids, LiveFrom: s.liveFrom,
		Floor: s.env.ReceivedFrom(), Limits: encoded, SizesOnly: sizesOnly,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("text values: %w", err)
	}
	for _, r := range rows {
		texts[r.ID], sizes[r.ID] = r.Value, int(r.Size)
	}
	return texts, sizes, nil
}
