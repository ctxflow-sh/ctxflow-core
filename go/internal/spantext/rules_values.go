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

// ValueRow is a row of a read: the key of its value and its part (nil for an inline value), whether it is the part that
// closes a split value, and whether the read left the earlier parts of its list out on purpose.
type ValueRow interface {
	ValueKey() (ValueKey, *int32)
	ClosesValue() bool
	EarlierLeftOut() bool
}

// Value is a value put together from the rows of a read: their places, in part order, and whether they are all of it.
// A value that is not whole lost a part, and every reader treats it as expired: it is never shown with a hole.
type Value struct {
	Rows  []int
	Whole bool
}

// Values are the values among the rows of a read, in the order of their first row. A part goes to the latest value of
// its key that does not have it yet, so a key sent twice in a span gives two values: the rows of a value must come before
// those of the next.
func Values[R ValueRow](rows []R) []Value {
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
			at = len(parts)
			latest[key] = at
			parts = append(parts, map[int32]int{})
		}
		parts[at][place] = i
	}
	values := make([]Value, len(parts))
	for at, places := range parts {
		values[at] = valueOf(rows, places)
	}
	return values
}

// valueOf is the value of the rows at places, by part. A split value is whole when its parts follow one another, from
// the first one (unless the read left the earlier ones out) to the one that closes it.
func valueOf[R ValueRow](rows []R, places map[int32]int) Value {
	order := slices.Sorted(maps.Keys(places))
	value := Value{Rows: make([]int, len(order))}
	for i, place := range order {
		value.Rows[i] = places[place]
	}
	first, last := rows[value.Rows[0]], rows[value.Rows[len(order)-1]]
	if _, part := first.ValueKey(); part == nil {
		value.Whole = true
		return value
	}
	followed := int(order[len(order)-1]-order[0]) == len(order)-1
	value.Whole = followed && (order[0] == 0 || first.EarlierLeftOut()) && last.ClosesValue()
	return value
}
