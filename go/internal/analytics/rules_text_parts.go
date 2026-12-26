package analytics

import (
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The text rows of a read as values: spantext.Values says which rows are of each value and whether they are whole, and the queries give each
// part's piece (the bytes before it, its content and the bytes after it). Pure.

// storedRow is a text row: the columns every read returns, and what only some reads say of it.
type storedRow struct {
	TextRowsByPairRow
	Structured, More bool
}

// ValueKey says which value the row is of, and which part of it.
func (r storedRow) ValueKey() (spantext.ValueKey, *int32) {
	return spantext.ValueKey{Seq: r.Seq, Location: r.Location, Key: r.Key, Position: r.Position}, r.Part
}

// ClosesValue is whether the row is the last part of its value.
func (r storedRow) ClosesValue() bool { return r.Closes }

// EarlierLeftOut is whether the read of the row left earlier messages out.
func (r storedRow) EarlierLeftOut() bool { return r.More }

// storedOf is the rows of a text read, as stored rows.
func storedOf[R TextRowsByPairRow | TextOmittedMarkersRow | ThinkingRowsRow](rows []R) []storedRow {
	out := make([]storedRow, len(rows))
	for i, r := range rows {
		out[i] = storedRow{TextRowsByPairRow: TextRowsByPairRow(r)}
	}
	return out
}

// shapedOf is storedOf for the reads that also say the shape of a value.
func shapedOf[R TextRowsBySpanRow | TextSideRowsRow](rows []R) []storedRow {
	out := make([]storedRow, len(rows))
	for i, r := range rows {
		s := TextSideRowsRow(r)
		out[i] = storedRow{
			Structured: s.Structured, More: s.More,
			Turn: s.Turn, ID: s.ID, Seq: s.Seq, TraceID: s.TraceID, SpanID: s.SpanID, Location: s.Location,
			Position: s.Position, Key: s.Key, Bytes: s.Bytes, Truncated: s.Truncated, ReceivedAt: s.ReceivedAt,
			OmittedKeys: s.OmittedKeys, Live: s.Live, Expired: s.Expired, Part: s.Part, Closes: s.Closes, Stored: s.Stored, Value: s.Value,
		}
	}
	return out
}

// joinValue is the text row of a value from its rows in part order: the id of the first, the size of all of them, live
// when all of them are, and expired when one of them is. A value that is not whole is expired: its size is that of the
// parts left.
func joinValue(rows []storedRow, whole bool) textRow {
	r := rows[0]
	value := textRow{
		ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position, Key: r.Key,
	}
	// What the first part says of the whole value; it is live until a part is not.
	value.Truncated, value.ReceivedAt, value.OmittedKeys, value.Live = r.Truncated, r.ReceivedAt, r.OmittedKeys, whole
	value.Structured, value.More, value.Partial = r.Structured, r.More, r.Part != nil && *r.Part > 0
	value.Expired = !whole
	for _, part := range rows {
		value.PartIDs = append(value.PartIDs, part.ID)
		value.Bytes += part.Bytes
		value.Stored += part.Stored
		value.Live, value.Expired = value.Live && part.Live, value.Expired || part.Expired
	}
	return value
}

// joinParts is one text row per value, and the places of its rows among rows.
func joinParts(rows []storedRow) (values []textRow, places [][]int) {
	stored := spantext.Values(rows)
	values, places = make([]textRow, len(stored)), make([][]int, len(stored))
	for i, value := range stored {
		parts := make([]storedRow, len(value.Rows))
		for n, at := range value.Rows {
			parts[n] = rows[at]
		}
		values[i], places[i] = joinValue(parts, value.Whole), value.Rows
	}
	return values, places
}

// joinRows is one text row per value.
func joinRows(rows []storedRow) []textRow {
	values, _ := joinParts(rows)
	return values
}

// wantedValue is a value to read: the rows that hold it, and the characters sent of it (nil for all).
type wantedValue struct {
	ID    int64   `json:"id"`
	Parts []int64 `json:"parts"`
	Chars *int    `json:"chars"`
}

// wantedValues is each of the rows whose id is in ids, once, with its limit.
func wantedValues(rows []*textRow, ids map[int64]bool, limits map[int64]int) []wantedValue {
	var out []wantedValue
	seen := map[int64]bool{}
	for _, r := range rows {
		if r == nil || !ids[r.ID] || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		want := wantedValue{ID: r.ID, Parts: r.PartIDs}
		if chars, ok := limits[r.ID]; ok {
			want.Chars = &chars
		}
		out = append(out, want)
	}
	slices.SortFunc(out, func(a, b wantedValue) int { return int(a.ID - b.ID) })
	return out
}

// joinValues is the value of each wanted value, its pieces put together, and the bytes a reader sends of each.
func joinValues(pieces []TextValuesRow) (texts map[int64]string, sizes map[int64]int) {
	texts, sizes = map[int64]string{}, map[int64]int{}
	builders := map[int64]*strings.Builder{}
	for _, p := range pieces {
		b := builders[p.ID]
		if b == nil {
			b = &strings.Builder{}
			builders[p.ID] = b
		}
		b.WriteString(p.Value)
		sizes[p.ID] += int(p.Size)
	}
	for id, b := range builders {
		texts[id] = b.String()
	}
	return texts, sizes
}
