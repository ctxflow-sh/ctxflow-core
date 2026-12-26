package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// textRowsOf is the values of the rows of a text read.
func textRowsOf[R TextRowsBySpanRow | TextRowsByPairRow | TextOmittedMarkersRow](rows []R) []textRow {
	stored := make([]storedRow, len(rows))
	for i, r := range rows {
		stored[i] = storedRow(r)
	}
	return joinRows(stored)
}

// turnRows is the rows of a read made for many turns at once, by turn ref.
type turnRows map[string][]textRow

// turnRowsOf is the values of the rows read for many turns, by turn ref; turnOf is the turn of each row.
func turnRowsOf(rows []storedRow, turnOf []string) turnRows {
	perTurn := map[string][]storedRow{}
	for i, r := range rows {
		perTurn[turnOf[i]] = append(perTurn[turnOf[i]], r)
	}
	out := turnRows{}
	for turn, stored := range perTurn {
		out[turn] = joinRows(stored)
	}
	return out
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
func readTurnRows(wanted []turnSpans, read func(spans []byte) ([]storedRow, []string, error)) (turnRows, error) {
	if len(wanted) == 0 {
		return turnRows{}, nil
	}
	spans, err := wantedJSON(wanted)
	if err != nil {
		return nil, err
	}
	rows, turnOf, err := read(spans)
	if err != nil {
		return nil, fmt.Errorf("turn text rows: %w", err)
	}
	return turnRowsOf(rows, turnOf), nil
}

// storedOf is the rows of a read of the turns wanted, with the turn of each.
func storedOf[R TextFallbackRowsRow | ThinkingRowsRow](rows []R) (stored []storedRow, turnOf []string) {
	stored, turnOf = make([]storedRow, len(rows)), make([]string, len(rows))
	for i, row := range rows {
		r := TextFallbackRowsRow(row)
		turnOf[i] = r.Turn
		stored[i] = storedRow{
			ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position, Key: r.Key,
			Bytes: r.Bytes, Truncated: r.Truncated, ReceivedAt: r.ReceivedAt, OmittedKeys: r.OmittedKeys, Live: r.Live,
			Expired: r.Expired, Part: r.Part,
		}
	}
	return stored, turnOf
}

// fallback reads, for each turn wanted, the rows of one role of its own spans, by turn ref: those of the latest copy of
// the span that starts first (or last) among the ones that have a text of the role.
func (s textScope) fallback(ctx context.Context, tx db.TenantTx, wanted []turnSpans, role semconv.TextRole, first bool) (turnRows, error) {
	return readTurnRows(wanted, func(spans []byte) ([]storedRow, []string, error) {
		rows, err := New(db.Q(tx)).TextFallbackRows(ctx, TextFallbackRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: fallbackKeys(role), KeyPattern: semconv.IndexedMessageKeyPattern(role),
			EventKeys: semconv.EventTextKeys(role), First: first, RowLimit: fallbackRows,
		})
		stored, turnOf := storedOf(rows)
		return stored, turnOf, err
	})
}

// thinkingRows reads, for each turn wanted, the rows of keys of its spans whose live value is or names reasoning.
func (s textScope) thinkingRows(ctx context.Context, tx db.TenantTx, wanted []turnSpans, keys []string) (turnRows, error) {
	return readTurnRows(wanted, func(spans []byte) ([]storedRow, []string, error) {
		rows, err := New(db.Q(tx)).ThinkingRows(ctx, ThinkingRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: keys, RowLimit: thinkingRowLimit,
		})
		stored, turnOf := storedOf(rows)
		return stored, turnOf, err
	})
}

// values reads the values of the rows whose id is in ids, each cut to its limit (see TextValues), and the bytes a
// reader sends of each; with sizesOnly no value is read out.
func (s textScope) values(ctx context.Context, tx db.TenantTx, rows []*textRow, ids map[int64]bool, limits map[int64]int, sizesOnly bool) (texts map[int64]string, sizes map[int64]int, err error) {
	wanted := wantedValues(rows, ids, limits)
	if len(wanted) == 0 {
		return map[int64]string{}, map[int64]int{}, nil
	}
	encoded, err := json.Marshal(wanted)
	if err != nil {
		return nil, nil, fmt.Errorf("wanted values: %w", err)
	}
	pieces, err := New(db.Q(tx)).TextValues(ctx, TextValuesParams{
		TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, LiveFrom: s.liveFrom,
		Floor: s.env.ReceivedFrom(), Wanted: encoded, SizesOnly: sizesOnly,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("text values: %w", err)
	}
	texts, sizes = joinValues(pieces)
	return texts, sizes, nil
}
