package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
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
	return textRowsOf(shapedOf(rows), allMessages), nil
}

// rowsByPair reads at most limit rows of the items; cut is true when there were more.
func (s textScope) rowsByPair(ctx context.Context, tx db.TenantTx, traceIDs []string, seqs []int64, pairs []string, limit int) (values []textRow, cut bool, err error) {
	rows, err := New(db.Q(tx)).TextRowsByPair(ctx, TextRowsByPairParams{
		LiveFrom: s.liveFrom, TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceIds: traceIDs,
		Floor: s.env.ReceivedFrom(), Seqs: seqs, Pairs: pairs, RowLimit: wire.Int32(limit + 1),
	})
	if err != nil {
		return nil, false, fmt.Errorf("item text rows: %w", err)
	}
	values = textRowsOf(storedOf(rows), allMessages)
	if len(values) > limit {
		return values[:limit], true, nil
	}
	return values, false, nil
}

func (s textScope) markers(ctx context.Context, tx db.TenantTx, traceIDs []string, seqs []int64, key string) ([]textRow, error) {
	rows, err := New(db.Q(tx)).TextOmittedMarkers(ctx, TextOmittedMarkersParams{
		TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, TraceIds: traceIDs,
		Seqs: seqs, OmittedKey: key, Floor: s.env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("text markers: %w", err)
	}
	return textRowsOf(storedOf(rows), allMessages), nil
}

// turnRows is the rows of a read made for many turns at once, by turn ref.
type turnRows map[string][]textRow

// turnRowsOf is the rows read for many turns, by turn ref; tail is as in textRowsOf.
func turnRowsOf(rows []storedRow, tail int64) turnRows {
	perTurn := map[string][]storedRow{}
	for _, r := range rows {
		perTurn[r.Turn] = append(perTurn[r.Turn], r)
	}
	out := turnRows{}
	for turn, stored := range perTurn {
		out[turn] = textRowsOf(stored, tail)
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
func readTurnRows(wanted []turnSpans, tail int64, read func(spans []byte) ([]storedRow, error)) (turnRows, error) {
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
	return turnRowsOf(rows, tail), nil
}

// allMessages is the tail of a side read that leaves no message out.
const allMessages = math.MaxInt32

// sideRows reads, for each turn wanted, the rows of one role of one of the spans wanted, by turn ref: those of the latest
// copy of the span that starts first (or last) among the ones that have a text of the role, or an omitted marker that
// stands for one. Of its messages, only the last tail of each list.
func (s textScope) sideRows(ctx context.Context, tx db.TenantTx, wanted []turnSpans, role semconv.TextRole, first bool, tail int64) (turnRows, error) {
	keys, patterns, eventKeys := roleKeys(role)
	// A model call that only called tools has an output, though it wrote no text.
	calls := []string{}
	if role == semconv.TextOutput {
		keys, calls = fallbackKeys(role), []string{semconv.IndexedCallKeyPattern(role)}
	}
	return readTurnRows(wanted, tail, func(spans []byte) ([]storedRow, error) {
		rows, err := New(db.Q(tx)).TextSideRows(ctx, TextSideRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: keys, KeyPatterns: patterns, CallPatterns: calls,
			EventKeys: eventKeys, OmittedKey: ingest.OmittedTextKey, ListKeys: semconv.MessageListKeys(), WrappedKeys: semconv.WrappedListKeys(), Tail: tail, First: first,
			RowLimit: fallbackRows,
		})
		return shapedOf(rows), err
	})
}

// thinkingRows reads, for each turn wanted, the rows of the outputs of its spans whose live value is or names reasoning.
func (s textScope) thinkingRows(ctx context.Context, tx db.TenantTx, wanted []turnSpans) (turnRows, error) {
	_, _, eventKeys := roleKeys(semconv.TextOutput)
	return readTurnRows(wanted, allMessages, func(spans []byte) ([]storedRow, error) {
		rows, err := New(db.Q(tx)).ThinkingRows(ctx, ThinkingRowsParams{
			Wanted: spans, Floor: s.env.ReceivedFrom(), LiveFrom: s.liveFrom,
			TenantID: s.env.TenantID, ProjectID: s.env.ProjectID, EnvironmentID: s.env.EnvironmentID, Keys: fallbackKeys(semconv.TextOutput),
			KeyPattern: semconv.IndexedMessageKeyPattern(semconv.TextOutput), EventKeys: eventKeys, RowLimit: thinkingRowLimit,
		})
		return storedOf(rows), err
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
