package analytics

import (
	"maps"
	"slices"
	"strings"
)

// The one place a split value is put back together. A value is stored either on one row or as one row per part (part 0,
// 1, …), whose content is kept apart; a read gives the rows of a value one after the other, in part order. Pure.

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
			OmittedKeys: s.OmittedKeys, Live: s.Live, Expired: s.Expired, Part: s.Part, Stored: s.Stored, Value: s.Value,
		}
	}
	return out
}

// valueIdentity is what the rows of one value share.
type valueIdentity struct {
	seq           int64
	location, key string
	position      int32
}

// valueRows are the places, among the rows of a read, of the rows of each value, in part order. A part goes to the
// latest value of its identity that does not have it yet, so a key sent twice in a span gives two values.
func valueRows(count int, row func(int) (valueIdentity, *int32)) [][]int {
	var values [][]int
	var parts []map[int32]int
	latest := map[valueIdentity]int{}
	for i := range count {
		identity, part := row(i)
		var place int32
		if part != nil {
			place = *part
		}
		at, ok := latest[identity]
		if ok {
			_, ok = parts[at][place]
			ok = !ok && part != nil
		}
		if !ok {
			at = len(values)
			latest[identity] = at
			values, parts = append(values, nil), append(parts, map[int32]int{})
		}
		parts[at][place] = i
	}
	for at, places := range parts {
		for _, place := range slices.Sorted(maps.Keys(places)) {
			values[at] = append(values[at], places[place])
		}
	}
	return values
}

// joinValue is the text row of a value from its rows in part order: the id of the first, the size of all of them, live
// when all of them are, and expired when one of them is.
func joinValue(rows []storedRow) textRow {
	r := rows[0]
	value := textRow{
		ID: r.ID, Seq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, Location: r.Location, Position: r.Position, Key: r.Key,
	}
	// What the first part says of the whole value; it is live until a part is not.
	value.Truncated, value.ReceivedAt, value.OmittedKeys, value.Live = r.Truncated, r.ReceivedAt, r.OmittedKeys, true
	value.Structured, value.More, value.Partial = r.Structured, r.More, r.Part != nil && *r.Part > 0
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
	places = valueRows(len(rows), func(i int) (valueIdentity, *int32) {
		r := rows[i]
		return valueIdentity{seq: r.Seq, location: r.Location, key: r.Key, position: r.Position}, r.Part
	})
	values = make([]textRow, len(places))
	for i, mine := range places {
		parts := make([]storedRow, len(mine))
		for n, at := range mine {
			parts[n] = rows[at]
		}
		values[i] = joinValue(parts)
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
