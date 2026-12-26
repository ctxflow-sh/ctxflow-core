package analytics

import (
	"math"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The search of the input a question comes from. An input that is more than a response holds is read from its end, so
// that the message of the person and what follows it are read before the older history. Pure.

// tailOf is the last n messages of a text, and whether that is all of it.
func tailOf(f found, n int) (found, bool) {
	groups := byMessage(f.parts)
	if len(groups) > n {
		f.parts = slices.Concat(groups[len(groups)-n:]...)
		return f, false
	}
	switch {
	case len(f.parts) == 1:
		row, whole := tailRow(f.parts[0].row, n)
		f.parts = []textPart{f.parts[0]}
		f.parts[0].row = row
		return f, whole
	case len(f.parts) == 0 && f.row != nil:
		row, whole := tailRow(f.row, n)
		f.row = row
		return f, whole
	}
	return f, true
}

// tailRow is a list of messages stored as parts, cut to its last n, and whether that is all of it.
func tailRow(r *textRow, n int) (*textRow, bool) {
	if _, list := semconv.MessageList(r.Key); !list || len(r.PartIDs) <= n {
		return r, true
	}
	tail := *r
	tail.PartIDs, tail.Partial = r.PartIDs[len(r.PartIDs)-n:], true
	return &tail, false
}

// liveRows is the rows that hold a value still, in order.
func liveRows(rows []*textRow) []*textRow {
	var live []*textRow
	for _, r := range rows {
		if r != nil && r.Live {
			live = append(live, r)
		}
	}
	return live
}

// overBudget is whether the values of a text are more than a budget holds.
func overBudget(f found, budget int64) bool {
	var size int64
	seen := map[int64]bool{}
	for _, r := range liveRows(f.rows()) {
		if !seen[r.ID] {
			seen[r.ID], size = true, size+int64(r.Stored)
		}
	}
	return size > budget
}

// search is where the search of the input of one turn is: the text it looks at, and how many of its last messages.
type search struct {
	head, at found
	tail     int
	// back is true once no text settled the question and the first one is read again.
	back bool
}

func newSearch(head found, budget int64) search {
	q := search{head: head}
	q.look(head, budget)
	return q
}

func (q *search) look(f found, budget int64) {
	q.at, q.tail = f, math.MaxInt32
	if overBudget(f, budget) {
		q.tail = questionTail
	}
}

// done takes the values of the messages looked at, and is whether the text is chosen; else what to look at is changed.
func (q *search) done(s shownTexts, budget int64) bool {
	read, whole := tailOf(q.at, q.tail)
	switch {
	case s.finds(read):
		return true
	case !whole:
		q.tail = min(q.tail, math.MaxInt32/questionTailGrowth) * questionTailGrowth
		return false
	case q.back || s.settles(read):
		return true
	case q.at.next != nil:
		q.look(*q.at.next, budget)
		return false
	}
	q.look(q.head, budget)
	q.back = true
	return false
}

// finds is whether the message of the person is among what was read of a text, or the text needs no search.
func (s shownTexts) finds(f found) bool {
	if marked(f) {
		return true
	}
	if !s.hasValue(f) {
		return false
	}
	sd := s.side(f, semconv.TextInput)
	at := sd.lastPerson()
	return sd.kind == sideRaw || (at >= 0 && sd.msgs[at].state != msgLost)
}
