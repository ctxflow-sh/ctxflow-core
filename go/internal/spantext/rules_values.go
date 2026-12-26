package spantext

import (
	"maps"
	"slices"
)

// The one place the rows of a stored value are put back together, for every reader: a value is stored either on one row
// or as one row per part (part 0, 1, …), whose content is kept apart. Pure.

// ValueKey is what the rows of one value share.
type ValueKey struct {
	Seq           int64
	Location, Key string
	Position      int32
}

// ValueRow is a row of a read: the key of its value and its part (nil for an inline value).
type ValueRow interface {
	ValueKey() (ValueKey, *int32)
}

// ValueRows are the places, among the rows of a read, of the rows of each value, in part order. A part goes to the latest value of its key that does not
// have it yet, so a key sent twice in a span gives two values: the rows of a value must come before those of the next.
func ValueRows[R ValueRow](rows []R) [][]int {
	var values [][]int
	var parts []map[int32]int
	latest := map[ValueKey]int{}
	for i, row := range rows {
		key, part := row.ValueKey()
		var place int32
		if part != nil {
			place = *part
		}
		at, ok := latest[key]
		if ok {
			_, ok = parts[at][place]
			ok = !ok && part != nil
		}
		if !ok {
			at = len(values)
			latest[key] = at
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
