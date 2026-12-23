package analytics

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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

// contextItem is an item that reached the model: the row that describes it, and every row of the turn that may hold its
// text, that one first.
type contextItem struct {
	source itemPlace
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

// received are the items that reached the model. Without a selection step they are all those of calls, in their order, an
// item that several of them returned at its first place.
func (d turnDelivery) received(calls []*DetailSpan) []sourcedItem {
	if d.hasSteps() {
		return d.result.Received
	}
	var out []sourcedItem
	at := map[itemKey]int{}
	for _, c := range calls {
		for i, row := range d.rows[c.SpanID] {
			key, source := d.result.canonical(row.Key), rowRef{SpanID: c.SpanID, Row: i}
			first, seen := at[key]
			switch {
			case !seen:
				at[key] = len(out)
				out = append(out, sourcedItem{Key: key, Source: source})
			// A row with the id of the item describes it better than one that has only its hash.
			case row.Key == key && d.rowAt(out[first].Source).Key != key:
				out[first].Source = source
			}
		}
	}
	return out
}

func (d turnDelivery) rowAt(at rowRef) deliveryRow { return d.rows[at.SpanID][at.Row] }

func (d turnDelivery) place(at rowRef) itemPlace {
	return itemPlace{call: d.in.trace.ByID[at.SpanID], rank: d.rowAt(at).Rank}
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
		source := d.rowAt(item.Source)
		copies := []itemPlace{d.place(item.Source)}
		// A copy with another text (another version of the item) comes after those with the same one.
		var others []itemPlace
		for _, at := range outputs[item.Key] {
			row := d.rowAt(at)
			switch {
			case at == item.Source:
			case source.TextHash != nil && row.TextHash != nil && *row.TextHash != *source.TextHash:
				others = append(others, d.place(at))
			default:
				copies = append(copies, d.place(at))
			}
		}
		out.items = append(out.items, contextItem{source: copies[0], copies: append(copies, others...)})
	}
	return out
}

// contextFound is an item that reached the model with the place its text is read from.
type contextFound struct {
	source, at itemPlace
	f          found
}

// foundContext picks the place of the text of each item: the first that has it whole, else the first that says most of it.
func foundContext(items []contextItem, rows turnTextRows) []contextFound {
	out := make([]contextFound, len(items))
	for i, item := range items {
		best := contextFound{source: item.source, at: item.source, f: rows.item(item.source.pair())}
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

// shownItem is an item that reached the model as a reader gets it: its facts are those of the row that describes it, and
// what that one does not declare is taken from the row with its text.
type shownItem struct {
	ItemRow
	source, at itemPlace
	f          found
}

// loadShownItems reads the rows of the items found, turn by turn, at once.
func loadShownItems(ctx context.Context, tx db.TenantTx, env db.Environment, turns []turnFound) ([][]shownItem, error) {
	var at []itemPosition
	for _, t := range turns {
		for _, item := range t.items {
			at = append(at, item.source.position())
			if item.at != item.source {
				at = append(at, item.at.position())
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
			row := rows[item.source.position()]
			if text := rows[item.at.position()]; row.Declared[declaredSourceID] == "" && text.Declared[declaredSourceID] != "" {
				row.Declared = text.Declared
			}
			out[i][j] = shownItem{ItemRow: row, source: item.source, at: item.at, f: item.f}
		}
	}
	return out, nil
}
