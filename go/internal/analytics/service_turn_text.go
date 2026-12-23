package analytics

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ReadTurnText is the text of one turn; NOT_FOUND when the environment has no such turn. With original, the question,
// the answer and the thinking are the stored values.
func (s *Service) ReadTurnText(ctx context.Context, c tenant.Context, environmentID, turnRef string, original bool) (out TurnText, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		view, err := loadTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		if view == nil {
			return apierr.New(apierr.NotFound, "Turn not found")
		}
		text, ok, err := readTurnText(ctx, tx, env, *view, original)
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
	itemRows
}

// itemRows are the text rows of items and the omitted markers of their spans, by span version and key; cut is true when
// there are more than were read.
type itemRows struct {
	bySeq map[int64]keyedRows
	cut   bool
}

// item is the text of an item.
func (r itemRows) item(it itemPair) found {
	row := pickText(r.bySeq[it.seq], itemContentKeys(it.rank))
	return found{row: row, unread: row == nil && r.cut}
}

// turnWant is a turn whose texts are read: every tool call of it and those read, with the items of each call (shown) or
// the ones that reached the model (context).
type turnWant struct {
	view         TurnView
	every, calls []*DetailSpan
	shown        []itemPair
	context      turnContext
}

// pairs are the items whose text is read.
func (w turnWant) pairs() []itemPair {
	out := slices.Clone(w.shown)
	for _, item := range w.context.items {
		for _, p := range item.copies {
			out = append(out, p.pair())
		}
	}
	return out
}

// turnFound is where the texts of a turn are, before their values are read. thinking is the rows that can hold
// reasoning, in span order.
type turnFound struct {
	prompt, answer found
	thinking       []*textRow
	calls          []callFound
	items          []contextFound
}

// rows is every row the turn can show.
func (f turnFound) rows() []*textRow {
	out := append([]*textRow{f.prompt.row, f.answer.row}, f.thinking...)
	for _, c := range f.calls {
		out = append(out, c.in.row, c.out.row, c.errText.row)
		for _, it := range c.items {
			out = append(out, it.f.row)
		}
	}
	for _, it := range f.items {
		out = append(out, it.f.row)
	}
	return out
}

// turnSpans is the spans of one turn where a role is looked for.
type turnSpans struct {
	Turn    string   `json:"turn"`
	TraceID string   `json:"trace_id"`
	SpanIDs []string `json:"span_ids"`
}

// fallbackRead says which rows of the own spans of a turn are read.
type fallbackRead struct {
	// first reads the first start first (the input), else the last (the output).
	first bool
	// thinking reads only the rows that can hold reasoning.
	thinking bool
}

// wantOf is a turn with at most maxTextCalls of its calls and the items they returned.
func wantOf(view TurnView, items map[string][]ItemRow) turnWant {
	every := callsOfTurn(view.Trace, view.SpanID)
	w := turnWant{view: view, every: every, calls: every[:min(len(every), maxTextCalls)]}
	for _, c := range w.calls {
		for _, it := range items[c.SpanID] {
			w.shown = append(w.shown, itemPair{callID: c.SpanID, rank: it.Rank, seq: c.Seq})
		}
	}
	return w
}

// readTurnText is the text of a turn as it is shown; with original, the question, the answer and the thinking are as they
// are stored.
func readTurnText(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, original bool) (TurnText, bool, error) {
	items, err := loadItems(ctx, tx, env, wantOf(view, nil).calls, maxItemsPerCall)
	if err != nil {
		return TurnText{}, false, err
	}
	store, days, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return TurnText{}, false, err
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	want := wantOf(view, items)
	all, err := scope.findTexts(ctx, tx, []turnWant{want})
	if err != nil {
		return TurnText{}, false, err
	}
	f := all[0]
	fetched := withinBudget(liveRows(f.rows()))
	values, _, err := scope.values(ctx, tx, sortedIDs(fetched), nil, false)
	if err != nil {
		return TurnText{}, false, err
	}
	show := shownTexts{values: values, fetched: fetched, original: original}
	out := TurnText{
		StoreText: store, RetentionDays: days, Prompt: show.question(f.prompt), Answer: show.answer(f.answer),
		Thinking: show.thinking(f.thinking), ToolCalls: make([]ToolCallText, len(f.calls)), ToolCallsTruncated: len(want.every) > maxTextCalls,
	}
	for i, c := range f.calls {
		out.ToolCalls[i] = show.call(c)
	}
	return out, true, nil
}

// call is the text of a tool call and of its items.
func (s shownTexts) call(c callFound) ToolCallText {
	out := ToolCallText{ToolCallID: c.id, Input: s.text(c.in), Output: s.text(c.out), Error: s.text(c.errText), Items: make([]ItemText, len(c.items))}
	for i, it := range c.items {
		out.Items[i] = ItemText{Rank: it.rank, Content: s.text(it.f)}
	}
	return out
}

// callFound is the texts of one tool call.
type callFound struct {
	id               string
	in, out, errText found
	items            []itemFound
}

// foundCalls is the texts of the calls shown and of their items.
func foundCalls(calls []*DetailSpan, shown []itemPair, rows turnTextRows) []callFound {
	callTexts := bySpanKey(rows.callRows)
	perCall := map[string][]itemFound{}
	for _, it := range shown {
		perCall[it.callID] = append(perCall[it.callID], itemFound{rank: it.rank, f: rows.item(it)})
	}
	out := make([]callFound, len(calls))
	for i, c := range calls {
		t := callTexts[c.SpanID]
		out[i] = callFound{
			id: c.SpanID, in: found{row: pickText(t, inputKeys)}, out: found{row: pickText(t, outputKeys)},
			errText: found{row: pickText(t, []string{ingest.StatusMessageKey})}, items: perCall[c.SpanID],
		}
	}
	return out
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

func sortedIDs(set map[int64]bool) []int64 {
	ids := make([]int64, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

type itemFound struct {
	rank int
	f    found
}

// findTexts finds the texts of these turns, in the same number of reads however many they are.
func (s textScope) findTexts(ctx context.Context, tx db.TenantTx, wants []turnWant) ([]turnFound, error) {
	rows, err := s.readRows(ctx, tx, wants)
	if err != nil {
		return nil, err
	}
	out := make([]turnFound, len(wants))
	for i, w := range wants {
		out[i].calls, out[i].items = foundCalls(w.calls, w.shown, rows[i]), foundContext(w.context.items, rows[i])
		root := bySpanKey(rows[i].root)[w.view.SpanID]
		out[i].prompt.row, out[i].answer.row = pickText(root, inputKeys), pickText(root, outputKeys)
	}
	return out, s.fillFromOwnSpans(ctx, tx, wants, out)
}

// fillFromOwnSpans gives each turn the roles its root lacks, from its own spans, and the rows that can hold its
// reasoning, from all of them.
func (s textScope) fillFromOwnSpans(ctx context.Context, tx db.TenantTx, wants []turnWant, out []turnFound) error {
	var firsts, lasts, all []turnSpans
	for i, w := range wants {
		spans := ownSpansOf(w)
		if len(spans.SpanIDs) > 0 && out[i].prompt.row == nil {
			firsts = append(firsts, spans)
		}
		if len(spans.SpanIDs) > 0 && out[i].answer.row == nil {
			lasts = append(lasts, spans)
		}
		spans.SpanIDs = append([]string{w.view.SpanID}, spans.SpanIDs...)
		all = append(all, spans)
	}
	prompts, err := s.fallback(ctx, tx, firsts, inputKeys, fallbackRead{first: true})
	if err != nil {
		return err
	}
	answers, err := s.fallback(ctx, tx, lasts, outputKeys, fallbackRead{})
	if err != nil {
		return err
	}
	thinkingKeys := append(slices.Clone(outputKeys), reasoningKey)
	thinking, err := s.fallback(ctx, tx, all, thinkingKeys, fallbackRead{first: true, thinking: true})
	if err != nil {
		return err
	}
	for i, w := range wants {
		if r := prompts[w.view.Ref]; len(r) > 0 {
			out[i].prompt.row = ownPick(r, inputKeys)
		}
		if r := answers[w.view.Ref]; len(r) > 0 {
			out[i].answer.row = ownPick(r, outputKeys)
		}
		out[i].thinking = latestRows(thinking[w.view.Ref])
	}
	return nil
}

// ownSpansOf is the LLM calls of a turn outside its tool calls.
func ownSpansOf(w turnWant) turnSpans {
	calls := map[string]bool{}
	for _, c := range w.every {
		calls[c.SpanID] = true
	}
	return turnSpans{Turn: w.view.Ref, TraceID: w.view.TraceID, SpanIDs: ownLlmSpans(w.view.Trace, w.view.SpanID, calls)}
}

// ownPick is the text of a role among the rows of the own spans: that of the span of the first row.
func ownPick(rows []textRow, keys []string) *textRow {
	span := rows[0].SpanID
	var mine []textRow
	for _, r := range rows {
		if r.SpanID == span {
			mine = append(mine, r)
		}
	}
	return pickText(bySpanKey(mine)[span], keys)
}

// latestRows keeps the latest copy of each (span, key), in the order each first appears.
func latestRows(rows []textRow) []*textRow {
	latest := bySpanKey(rows)
	seen := map[*textRow]bool{}
	var out []*textRow
	for _, r := range rows {
		if l := latest[r.SpanID][r.Key]; !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

// readRows reads the rows these turns show, turn by turn: the root's inputs and outputs, those of the calls shown, the
// item texts and the omitted markers of the spans that returned items.
func (s textScope) readRows(ctx context.Context, tx db.TenantTx, wants []turnWant) ([]turnTextRows, error) {
	var traceIDs, spanIDs []string
	var shown []itemPair
	for _, w := range wants {
		traceIDs = append(traceIDs, w.view.TraceID)
		spanIDs = append(spanIDs, w.view.SpanID)
		for _, c := range w.calls {
			spanIDs = append(spanIDs, c.SpanID)
		}
		shown = append(shown, w.pairs()...)
	}
	keys := append(append([]string{ingest.OmittedTextKey, ingest.StatusMessageKey}, inputKeys...), outputKeys...)
	bySpan, err := s.rowsBySpan(ctx, tx, traceIDs, spanIDs, keys)
	if err != nil {
		return nil, err
	}
	items, err := s.readItemRows(ctx, tx, traceIDs, shown, maxItemRows*len(wants))
	if err != nil {
		return nil, err
	}
	perSpan := map[string][]textRow{}
	for _, r := range bySpan {
		perSpan[r.TraceID+"-"+r.SpanID] = append(perSpan[r.TraceID+"-"+r.SpanID], r)
	}
	out := make([]turnTextRows, len(wants))
	for i, w := range wants {
		out[i].itemRows = items
		out[i].root = perSpan[w.view.TraceID+"-"+w.view.SpanID]
		for _, c := range w.calls {
			out[i].callRows = append(out[i].callRows, perSpan[w.view.TraceID+"-"+c.SpanID]...)
		}
	}
	return out, nil
}

// readItemRows reads the texts of the items shown, at most limit rows, and the omitted markers of their spans.
func (s textScope) readItemRows(ctx context.Context, tx db.TenantTx, traceIDs []string, shown []itemPair, limit int) (itemRows, error) {
	var out itemRows
	if len(shown) == 0 {
		return out, nil
	}
	seqs, pairs := itemKeyPairs(shown)
	rows, err := s.rowsByPair(ctx, tx, traceIDs, uniqueSeqs(seqs), pairs, limit+1)
	if err != nil {
		return out, err
	}
	markers, err := s.markers(ctx, tx, traceIDs, uniqueSeqs(seqs), ingest.OmittedTextKey)
	if err != nil {
		return out, err
	}
	out.cut = len(rows) > limit
	out.bySeq = bySeqKey(slices.Concat(rows[:min(len(rows), limit)], markers))
	return out, nil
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
