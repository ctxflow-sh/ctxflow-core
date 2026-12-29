package analytics

import (
	"cmp"
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// What reached the model in a turn: the items the chat shows and a judge reads. Which ones they are is the delivery rule
// of the turn page (rules_delivery.go); this adds where the text of each one is stored.

// itemPlace is an item in the output of a call.
type itemPlace struct {
	call *DetailSpan
	rank int
}

func (p itemPlace) position() itemPosition { return itemPosition{SpanRowID: p.call.ID, Rank: p.rank} }

func (p itemPlace) pair() itemPair {
	return itemPair{callID: p.call.SpanID, rank: p.rank, seq: p.call.Seq}
}

// contextItem is an item that reached the model: the rows of the turn that hold the version of it that did, the best one
// to show first.
type contextItem struct {
	key    itemKey
	copies []itemPlace
}

// turnContext is the items that reached the model in a turn. cut is true when there are more than are read.
type turnContext struct {
	delivery turnDelivery
	items    []contextItem
	cut      bool
}

// contextLimits is how many items of one call, and of the whole turn, are read.
type contextLimits struct{ perCall, perTurn int }

func (d turnDelivery) hasSteps() bool { return len(d.result.Steps) > 0 }

// returnedItems is whether a call passed on some item.
func (d turnDelivery) returnedItems(c *DetailSpan) bool {
	return slices.ContainsFunc(d.rows[c.SpanID], func(r deliveryRow) bool { return !r.Dropped })
}

// hasChunks is whether some of these items is a chunk of a document.
func hasChunks(rows []deliveryRow) bool {
	return slices.ContainsFunc(rows, func(r deliveryRow) bool { return r.Key.Kind == chunkKind })
}

// repeatsChunks is whether a retrieval that recorded no item is inside or around one that recorded chunks: an
// instrumentation can make a span for the public call and one for its implementation, and both hold the same output. One
// that recorded records is another read.
func (d turnDelivery) repeatsChunks(c *DetailSpan) bool {
	if len(d.rows[c.SpanID]) > 0 {
		return false
	}
	above := ancestorsOf(d.in.trace, c)
	return slices.ContainsFunc(d.spans, func(s deliverySpan) bool {
		return hasChunks(s.Rows) && callKindOf(d.in.trace.ByID[s.SpanID]) == semconv.ToolKindRetrieval &&
			(above[s.SpanID] || s.Ancestors[c.SpanID])
	})
}

// received are the items that reached the model. Without a selection step they are all those of calls, each at the place
// where it first came.
func (d turnDelivery) received(calls []*DetailSpan) []sourcedItem {
	if d.hasSteps() {
		return d.result.Received
	}
	first := d.firstCalls(calls)
	items := slices.DeleteFunc(slices.Clone(d.result.Received), func(item sourcedItem) bool { return first[item.Key].call == nil })
	slices.SortFunc(items, func(a, b sourcedItem) int {
		x, y := first[a.Key], first[b.Key]
		return cmp.Or(compareCalls(x.call, y.call), cmp.Compare(x.rank, y.rank))
	})
	return items
}

// firstCalls is where each item of these calls first came.
func (d turnDelivery) firstCalls(calls []*DetailSpan) map[itemKey]itemPlace {
	out := map[itemKey]itemPlace{}
	for _, c := range calls {
		for _, row := range d.rows[c.SpanID] {
			if key := d.result.canonical(row.Key); !row.Dropped && out[key].call == nil {
				out[key] = itemPlace{call: c, rank: row.Rank}
			}
		}
	}
	return out
}

func (d turnDelivery) rowAt(at rowRef) deliveryRow { return d.rows[at.SpanID][at.Row] }

func (d turnDelivery) place(at rowRef) itemPlace {
	return itemPlace{call: d.in.trace.ByID[at.SpanID], rank: d.rowAt(at).Rank}
}

// placeInCall is the position of an item among those its call passed on, from 1, and how many these are.
func (d turnDelivery) placeInCall(p itemPlace) (position, total int) {
	for _, row := range d.rows[p.call.SpanID] {
		if row.Dropped {
			continue
		}
		total++
		if row.Rank <= p.rank {
			position++
		}
	}
	return position, total
}

// outputs are the rows that passed on each item: those of the retrievals and reads, then those of the selection steps,
// each from the last call to the first.
func (d turnDelivery) outputs() map[itemKey][]rowRef {
	out := map[itemKey][]rowRef{}
	for _, steps := range []bool{false, true} {
		for _, s := range slices.Backward(d.spans) {
			if s.Step != steps {
				continue
			}
			for i, row := range s.Rows {
				if !row.Dropped {
					key := d.result.canonical(row.Key)
					out[key] = append(out[key], rowRef{SpanID: s.SpanID, Row: i})
				}
			}
		}
	}
	return out
}

// contextOf is these items with the places of their text, within the limits.
func (d turnDelivery) contextOf(items []sourcedItem, limits contextLimits) turnContext {
	out := turnContext{delivery: d}
	outputs := d.outputs()
	perCall := map[string]int{}
	for _, item := range items {
		if perCall[item.Source.SpanID] >= limits.perCall || len(out.items) >= limits.perTurn {
			out.cut = true
			continue
		}
		perCall[item.Source.SpanID]++
		out.items = append(out.items, contextItem{key: item.Key, copies: d.textCopies(item, outputs[item.Key])})
	}
	return out
}

// textCopies are the outputs of an item that hold the text that reached the model: that of the copy that was passed on last.
// Its text hash says which; when it has none, that of the row that describes the item does. A copy with another hash holds
// another version. A copy with no hash counts only when the item has one version in the turn, as then nothing says that
// they differ.
func (d turnDelivery) textCopies(item sourcedItem, outputs []rowRef) []itemPlace {
	versions := map[string]bool{}
	for _, at := range outputs {
		if hash := d.rowAt(at).TextHash; hash != nil {
			versions[*hash] = true
		}
	}
	passed := d.rowAt(item.Passed).TextHash
	wanted := cmp.Or(passed, d.rowAt(item.Source).TextHash)
	// The call of the row that describes the item goes first, with the first place of the item in it.
	var described, others []itemPlace
	for _, at := range outputs {
		hash := d.rowAt(at).TextHash
		same := len(versions) <= 1
		if hash != nil && wanted != nil {
			same = *hash == *wanted
		}
		if !same && at != item.Passed && (at != item.Source || passed != nil) {
			continue
		}
		if at.SpanID == item.Source.SpanID {
			described = append(described, d.place(at))
		} else {
			others = append(others, d.place(at))
		}
	}
	return append(described, others...)
}

// contextFound is an item that reached the model with the place its text is read from.
type contextFound struct {
	contextItem
	at itemPlace
	f  found
}

// foundContext picks the place of the text of each item: the first that has it whole, else the first that says most of it.
func foundContext(items []contextItem, rows turnTextRows) []contextFound {
	out := make([]contextFound, len(items))
	for i, item := range items {
		best := contextFound{contextItem: item, at: item.copies[0], f: rows.item(item.copies[0].pair())}
		for _, p := range item.copies[1:] {
			if f := rows.item(p.pair()); textRank(f) > textRank(best.f) {
				best.at, best.f = p, f
			}
		}
		out[i] = best
	}
	return out
}

// textRank orders what is known of a text: whole, cut, expired, over the cap, not read, nothing.
func textRank(f found) int {
	switch {
	case f.row == nil && !f.unread:
		return 0
	case f.row == nil:
		return 1
	case f.row.Live && !f.row.Truncated:
		return 5
	case f.row.Live:
		return 4
	case f.row.Expired:
		return 3
	}
	return 2
}

// shownItem is an item that reached the model as a reader gets it. Its facts are those of the row its text is read from;
// when that one declares no source, it is that of another row with the same version.
type shownItem struct {
	ItemRow
	at itemPlace
	f  found
}

// loadShownItems reads the rows of the items found, turn by turn, at once.
func loadShownItems(ctx context.Context, tx db.TenantTx, env db.Environment, turns []turnFound) ([][]shownItem, error) {
	var at []itemPosition
	for _, t := range turns {
		for _, item := range t.items {
			for _, p := range item.copies {
				at = append(at, p.position())
			}
		}
	}
	rows, err := loadItemsAt(ctx, tx, env, at)
	if err != nil {
		return nil, err
	}
	out := make([][]shownItem, len(turns))
	for i, t := range turns {
		out[i] = make([]shownItem, len(t.items))
		for j, item := range t.items {
			out[i][j] = shownItem{ItemRow: item.facts(rows), at: item.at, f: item.f}
		}
	}
	return out, nil
}

// facts is the row of an item, under the id it is known by in the turn.
func (c contextFound) facts(rows map[itemPosition]ItemRow) ItemRow {
	out := rows[c.at.position()]
	out.Kind, out.ItemRef = c.key.Kind, c.key.Ref
	for _, p := range c.copies {
		if other := rows[p.position()]; out.Declared[declaredSourceID] == "" && other.Declared[declaredSourceID] != "" {
			out.Declared = other.Declared
		}
	}
	return out
}
