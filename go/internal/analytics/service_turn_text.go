package analytics

import (
	"context"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ReadTurnText is the text of one turn; NOT_FOUND when the environment has no such turn.
func (s *Service) ReadTurnText(ctx context.Context, c tenant.Context, environmentID, turnRef string) (out TurnText, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		view, err := loadTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		if view == nil {
			return apierr.New(apierr.NotFound, "Turn not found")
		}
		text, ok, err := readTurnText(ctx, tx, env, *view)
		if err != nil {
			return err
		}
		if !ok {
			return apierr.New(apierr.NotFound, "Turn not found")
		}
		out = text
		return nil
	})
	return out, err
}

// turnTextRows are the rows a turn shows, read by span and key.
type turnTextRows struct {
	root, callRows []textRow
	itemRows       []textRow
	markers        []textRow
	itemsCut       bool
}

func readTurnText(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView) (TurnText, bool, error) {
	every := callsOfTurn(view.Trace, view.SpanID)
	calls := every[:min(len(every), maxTextCalls)]
	items, err := loadItems(ctx, tx, env, calls, maxItemsPerCall)
	if err != nil {
		return TurnText{}, false, err
	}
	store, days, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return TurnText{}, false, err
	}
	scope := textScope{env: env, traceID: view.TraceID, liveFrom: time.Now().AddDate(0, 0, -days)}
	var shown []itemPair
	for _, c := range calls {
		for _, it := range items[c.SpanID] {
			shown = append(shown, itemPair{callID: c.SpanID, rank: it.Rank, seq: c.Seq})
		}
	}
	rows, err := scope.readRows(ctx, tx, view, calls, shown)
	if err != nil {
		return TurnText{}, false, err
	}
	callSpans := map[string]bool{}
	for _, c := range every {
		callSpans[c.SpanID] = true
	}
	rootTexts := bySpanKey(rows.root)[view.SpanID]
	own := ownLlmSpans(view.Trace, view.SpanID, callSpans)
	prompt, err := scope.rolePick(ctx, tx, rootTexts, inputKeys, own, true)
	if err != nil {
		return TurnText{}, false, err
	}
	answer, err := scope.rolePick(ctx, tx, rootTexts, outputKeys, own, false)
	if err != nil {
		return TurnText{}, false, err
	}
	callTexts := bySpanKey(rows.callRows)
	itemBySeq := bySeqKey(append(append([]textRow(nil), rows.itemRows...), rows.markers...))
	perCall := map[string][]itemFound{}
	for _, it := range shown {
		f := found{row: pickText(itemBySeq[it.seq], itemContentKeys(it.rank))}
		if f.row == nil && rows.itemsCut {
			f.unread = true
		}
		perCall[it.callID] = append(perCall[it.callID], itemFound{rank: it.rank, f: f})
	}
	type callFound struct {
		id               string
		in, out, errText found
		items            []itemFound
	}
	shownCalls := make([]callFound, len(calls))
	for i, c := range calls {
		t := callTexts[c.SpanID]
		shownCalls[i] = callFound{
			id: c.SpanID, in: found{row: pickText(t, inputKeys)}, out: found{row: pickText(t, outputKeys)},
			errText: found{row: pickText(t, []string{ingest.StatusMessageKey})}, items: perCall[c.SpanID],
		}
	}
	candidates := []*textRow{prompt.row, answer.row}
	for _, c := range shownCalls {
		candidates = append(candidates, c.in.row, c.out.row, c.errText.row)
		for _, it := range c.items {
			candidates = append(candidates, it.f.row)
		}
	}
	var live []*textRow
	for _, r := range candidates {
		if r != nil && r.Live {
			live = append(live, r)
		}
	}
	fetched := withinBudget(live)
	ids := make([]int64, 0, len(fetched))
	for id := range fetched {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	values, err := scope.values(ctx, tx, ids)
	if err != nil {
		return TurnText{}, false, err
	}
	view2 := func(f found) TextValue { return textView(f, values, fetched) }
	out := TurnText{
		StoreText: store, RetentionDays: days, Prompt: view2(prompt), Answer: view2(answer),
		ToolCalls: make([]ToolCallText, len(shownCalls)), ToolCallsTruncated: len(every) > maxTextCalls,
	}
	for i, c := range shownCalls {
		t := ToolCallText{ToolCallID: c.id, Input: view2(c.in), Output: view2(c.out), Error: view2(c.errText), Items: make([]ItemText, len(c.items))}
		for j, it := range c.items {
			t.Items[j] = ItemText{Rank: it.rank, Content: view2(it.f)}
		}
		out.ToolCalls[i] = t
	}
	return out, true, nil
}

type itemFound struct {
	rank int
	f    found
}

// readRows reads the rows a turn shows: the root's inputs and outputs, those of the calls shown, the item texts and the
// omitted markers of the spans that returned items.
func (s textScope) readRows(ctx context.Context, tx db.TenantTx, view TurnView, calls []*DetailSpan, shown []itemPair) (turnTextRows, error) {
	var out turnTextRows
	var err error
	rootKeys := append(append([]string{ingest.OmittedTextKey}, inputKeys...), outputKeys...)
	if out.root, err = s.rowsBySpan(ctx, tx, []string{view.SpanID}, rootKeys); err != nil {
		return out, err
	}
	if len(calls) > 0 {
		ids := make([]string, len(calls))
		for i, c := range calls {
			ids[i] = c.SpanID
		}
		keys := append(append(append([]string{ingest.OmittedTextKey, ingest.StatusMessageKey}, inputKeys...), outputKeys...))
		if out.callRows, err = s.rowsBySpan(ctx, tx, ids, keys); err != nil {
			return out, err
		}
	}
	if len(shown) == 0 {
		return out, nil
	}
	seqs, pairs := itemKeyPairs(shown)
	rows, err := s.rowsByPair(ctx, tx, uniqueSeqs(seqs), pairs, maxItemRows+1)
	if err != nil {
		return out, err
	}
	out.itemsCut = len(rows) > maxItemRows
	out.itemRows = rows[:min(len(rows), maxItemRows)]
	callSeqs := uniqueSeqs(seqs)
	out.markers, err = s.markers(ctx, tx, callSeqs, ingest.OmittedTextKey)
	return out, err
}

func uniqueSeqs(in []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// rolePick is the text of a role of the turn: the root's, else the first input (or the last output) of its own spans.
func (s textScope) rolePick(ctx context.Context, tx db.TenantTx, root keyedRows, keys, own []string, first bool) (found, error) {
	if r := pickText(root, keys); r != nil {
		return found{row: r}, nil
	}
	if len(own) == 0 {
		return found{}, nil
	}
	rows, err := s.fallback(ctx, tx, own, keys, first)
	if err != nil || len(rows) == 0 {
		return found{}, err
	}
	span := rows[0].SpanID
	var mine []textRow
	for _, r := range rows {
		if r.SpanID == span {
			mine = append(mine, r)
		}
	}
	return found{row: pickText(bySpanKey(mine)[span], keys)}, nil
}
