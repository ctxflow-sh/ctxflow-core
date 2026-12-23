package analytics

import (
	"slices"
	"unicode/utf8"
)

// How a page of a chat is picked and what of each turn it shows. Pure.

const (
	// The most characters the chat shows of each kind of text; getTurnText has them whole.
	chatMessageRunes  = 16_000
	chatThinkingRunes = 8_000
	chatToolRunes     = 4_000
	chatChunkRunes    = 2_000
	// chatChunksPerCall is the items of one call the chat shows.
	chatChunksPerCall = 50
	// chatChunksPerTurn is the items of one turn the chat shows.
	chatChunksPerTurn = 200
	// chatPageBytes is the size a page aims at, and chatTextOverhead what each text adds besides its value.
	chatPageBytes    = 1 << 20
	chatTextOverhead = 200

	cursorAfter  = "after"
	cursorBefore = "before"
)

// chatText is a text cut to at most limit characters.
func chatText(v TextValue, limit int) ChatText {
	out := ChatText{TextValue: v, Cleaned: v.cleaned}
	if v.Text == nil || utf8.RuneCountInString(*v.Text) <= limit {
		return out
	}
	text := string([]rune(*v.Text)[:limit])
	out.Text, out.Cut = &text, true
	return out
}

// chatRange is the turns [from, to) of a page of at most limit turns: from the turn named open (the first without one),
// or after or before the turn the cursor names. backward says the page ends at to and grows towards the start. ok is
// false for a cursor that names no turn of these.
func chatRange(refs []string, open, cursor string, limit int) (from, to int, backward, ok bool) {
	if cursor == "" {
		from = max(slices.Index(refs, open), 0)
		return from, min(from+limit, len(refs)), false, true
	}
	parts := decodeCursor(cursor)
	if len(parts) != 2 {
		return 0, 0, false, false
	}
	direction, _ := parts[0].(string)
	ref, _ := parts[1].(string)
	at := slices.Index(refs, ref)
	switch {
	case at >= 0 && direction == cursorAfter:
		return at + 1, min(at+1+limit, len(refs)), false, true
	case at >= 0 && direction == cursorBefore:
		return max(at-limit, 0), at, true, true
	}
	return 0, 0, false, false
}

// chatCursors are the cursors around the page [from, to) of refs; nil where no turn is left.
func chatCursors(refs []string, from, to int) (prev, next *string) {
	if from > 0 && from < len(refs) {
		c := encodeCursor(cursorBefore, refs[from])
		prev = &c
	}
	if to < len(refs) && to > 0 {
		c := encodeCursor(cursorAfter, refs[to-1])
		next = &c
	}
	return prev, next
}

// pageWithinBytes narrows the turns [0, len(sizes)) of a page to those whose texts fit in one response, keeping at least
// one: from the start, or with backward from the end.
func pageWithinBytes(sizes []int, backward bool) (from, to int) {
	budget := chatPageBytes
	for n := range sizes {
		i := n
		if backward {
			i = len(sizes) - 1 - n
		}
		if budget -= sizes[i]; budget < 0 && n > 0 {
			if backward {
				return i + 1, len(sizes)
			}
			return 0, i
		}
	}
	return 0, len(sizes)
}

// chunkSourceName is the name of the source of an item: the title of its source, else its source id, else its ref.
func chunkSourceName(item ItemRow, titles map[string]string) string {
	id := item.Declared[declaredSourceID]
	if title := titles[id]; id != "" && title != "" {
		return title
	}
	if id != "" {
		return id
	}
	return item.ItemRef
}
