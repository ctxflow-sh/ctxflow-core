package analytics

import (
	"slices"
	"strings"
)

// The one place a split value is put back together. A value is stored either on one row or as one row per part (part 0,
// 1, …), whose content is kept apart; a read gives the rows of a value one after the other, in part order. Pure.

// storedRow is a text row as a read returns it, without its value.
type storedRow = TextRowsBySpanRow

// continuesValue is whether a row is a further part of the value of the rows before it.
func continuesValue(part *int32) bool { return part != nil && *part > 0 }

// joinRows is one text row per value: its size is that of all its parts, it is live when all of them are, and expired
// when one of them is.
func joinRows(rows []storedRow) []textRow {
	out := make([]textRow, 0, len(rows))
	for _, r := range rows {
		if continuesValue(r.Part) && len(out) > 0 {
			value := &out[len(out)-1]
			value.PartIDs = append(value.PartIDs, r.ID)
			value.Bytes += r.Bytes
			value.Live, value.Expired = value.Live && r.Live, value.Expired || r.Expired
			continue
		}
		out = append(out, textRow{
			ID: r.ID, PartIDs: []int64{r.ID}, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location,
			Position: r.Position, Key: r.Key, Bytes: r.Bytes, Truncated: r.Truncated, ReceivedAt: r.ReceivedAt,
			OmittedKeys: r.OmittedKeys, Live: r.Live, Expired: r.Expired,
		})
	}
	return out
}

// joinQuestionRows is one question row per value, with its value: none when one of its parts is not live.
func joinQuestionRows(rows []QuestionRowsRow) []questionRow {
	var out []questionRow
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && continuesValue(rows[end].Part) {
			end++
		}
		parts := make([]storedRow, 0, end-start)
		var value strings.Builder
		for _, r := range rows[start:end] {
			parts = append(parts, storedRow{
				ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position,
				Key: r.Key, Bytes: r.Bytes, Truncated: r.Truncated, ReceivedAt: r.ReceivedAt, OmittedKeys: r.OmittedKeys,
				Live: r.Live, Expired: r.Expired, Part: r.Part,
			})
			value.WriteString(r.Value)
		}
		row := questionRow{textRow: joinRows(parts)[0]}
		if row.Live {
			row.Value = value.String()
		}
		out = append(out, row)
		start = end
	}
	return out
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
