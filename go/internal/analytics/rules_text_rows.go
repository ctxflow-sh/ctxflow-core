package analytics

import (
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// The rows of a text read and the values read for them. A row is one value: inline on it, or split in contents that
// spantext.LayoutOf puts back together. Pure.

// storedRow is a text row: the columns every read returns, and what only some reads say of it.
type storedRow struct {
	TextRowsByPairRow
	Structured, More bool
}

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
			OmittedKeys: s.OmittedKeys, Live: s.Live, Expired: s.Expired, Contents: s.Contents, Object: s.Object, Stored: s.Stored,
			Value: s.Value,
		}
	}
	return out
}

// textRowsOf is the rows of a read; tail is the messages the read took of each list, from its end.
func textRowsOf(rows []storedRow, tail int64) []textRow {
	out := make([]textRow, len(rows))
	for i, r := range rows {
		row := textRow{
			ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position, Key: r.Key,
			Bytes: r.Bytes, Truncated: r.Truncated, ReceivedAt: r.ReceivedAt, OmittedKeys: r.OmittedKeys, Live: r.Live,
			Expired: r.Expired, Structured: r.Structured, More: r.More, Contents: int(r.Contents), Object: r.Object,
		}
		if tail < int64(row.layout().Elements) {
			row.Last = int(tail)
		}
		row.Stored = r.Stored + wire.Int32(row.layout().Overhead())
		out[i] = row
	}
	return out
}

// layout is how the contents of a split value make what the row reads of it.
func (r *textRow) layout() spantext.Layout {
	return spantext.LayoutOf(r.Key, r.Contents, r.Object, r.Last)
}

// wantedValue is a value to read: its row, the characters sent of it (nil for all) and the layout of its contents.
type wantedValue struct {
	ID        int64  `json:"id"`
	Chars     *int   `json:"chars"`
	From      int    `json:"from_ord"`
	CommaFrom int    `json:"comma_from"`
	CommaTo   int    `json:"comma_to"`
	Opening   string `json:"opening"`
	Closing   string `json:"closing"`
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
		layout := r.layout()
		want := wantedValue{
			ID: r.ID, From: layout.From, CommaFrom: layout.CommaFrom, CommaTo: layout.CommaTo,
			Opening: layout.Open, Closing: layout.Close,
		}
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
