package analytics

import (
	"context"
	"maps"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ingest"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// ReadTurnText is the text of one turn; NOT_FOUND when the environment has no such turn. With original, the question,
// the answer and the thinking are the stored values.
func (s *Service) ReadTurnText(ctx context.Context, c tenant.Context, environmentID, turnRef string, original bool) (out TurnText, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		view, err := requireTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		text, ok, err := readTurnTextAs(ctx, tx, env, *view, original)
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

// turnWant is a turn whose texts are read: every tool call of it, those read and their items.
type turnWant struct {
	view         TurnView
	every, calls []*DetailSpan
	shown        []itemPair
}

// turnFound is where the texts of a turn are, before their values are read. thinking is the rows that can hold
// reasoning, in span order.
type turnFound struct {
	prompt, answer found
	thinking       []*textRow
	calls          []callFound
}

// rows is every row the turn can show.
func (f turnFound) rows() []*textRow {
	out := append(f.prompt.rows(), f.answer.rows()...)
	out = append(out, f.thinking...)
	for _, c := range f.calls {
		out = append(out, c.in.rows()...)
		out = append(out, c.out.rows()...)
		out = append(out, c.errText.rows()...)
		for _, it := range c.items {
			out = append(out, it.f.row)
		}
	}
	return out
}

// turnSpans is the spans of one turn where a role is looked for.
type turnSpans struct {
	Turn    string   `json:"turn"`
	TraceID string   `json:"trace_id"`
	SpanIDs []string `json:"span_ids"`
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

// readCalls is the calls a text read covers of these turns.
func readCalls(views []TurnView) []*DetailSpan {
	var out []*DetailSpan
	for _, v := range views {
		every := callsOfTurn(v.Trace, v.SpanID)
		out = append(out, every[:min(len(every), maxTextCalls)]...)
	}
	return out
}

// readTurnText is the text of a turn as it is shown and judged.
func readTurnText(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView) (TurnText, bool, error) {
	return readTurnTextAs(ctx, tx, env, view, false)
}

// readTurnTextAs is readTurnText; with original, the question, the answer and the thinking are as they are stored.
func readTurnTextAs(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, original bool) (TurnText, bool, error) {
	items, err := loadItems(ctx, tx, env, readCalls([]TurnView{view}), maxItemsPerCall)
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
	fetched, _ := fitBudget(liveRows(f.rows()), maxResponseTextBytes)
	values, _, err := scope.values(ctx, tx, slices.Sorted(maps.Keys(fetched)), nil, false)
	if err != nil {
		return TurnText{}, false, err
	}
	show := shownTexts{values: values, fetched: fetched, original: original}
	out := TurnText{
		StoreText: store, RetentionDays: days, Prompt: show.question(f.prompt), Answer: show.answer(f.answer),
		Thinking: show.thinking(f.thinking), ToolCalls: make([]ToolCallText, len(f.calls)), ToolCallsTruncated: len(want.every) > maxTextCalls,
	}
	for i, c := range f.calls {
		t := ToolCallText{ToolCallID: c.id, Input: show.tool(c.in), Output: show.tool(c.out), Error: show.text(c.errText), Items: make([]ItemText, len(c.items))}
		for j, it := range c.items {
			t.Items[j] = ItemText{Rank: it.rank, Content: show.text(it.f)}
		}
		out.ToolCalls[i] = t
	}
	return out, true, nil
}

// callFound is the texts of one tool call.
type callFound struct {
	id               string
	in, out, errText found
	items            []itemFound
}

// foundCalls is the texts of the calls shown and of their items.
func foundCalls(calls []*DetailSpan, shown []itemPair, rows turnTextRows) []callFound {
	callTexts := bySpan(rows.callRows)
	itemBySeq := bySeqKey(append(append([]textRow(nil), rows.itemRows...), rows.markers...))
	perCall := map[string][]itemFound{}
	for _, it := range shown {
		f := found{row: pickText(itemBySeq[it.seq], itemContentKeys(it.rank))}
		if f.row == nil && rows.itemsCut {
			f.unread = true
		}
		perCall[it.callID] = append(perCall[it.callID], itemFound{rank: it.rank, f: f})
	}
	out := make([]callFound, len(calls))
	for i, c := range calls {
		t := callTexts[c.SpanID]
		out[i] = callFound{id: c.SpanID, in: pickRole(t, semconv.TextInput), out: pickRole(t, semconv.TextOutput), items: perCall[c.SpanID]}
		if t != nil {
			out[i].errText = found{row: pickText(t.keyed, []string{ingest.StatusMessageKey})}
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
		out[i].calls = foundCalls(w.calls, w.shown, rows[i])
		root := bySpan(rows[i].root)[w.view.SpanID]
		out[i].prompt, out[i].answer = pickRole(root, semconv.TextInput), pickRole(root, semconv.TextOutput)
	}
	return out, s.fillFromOwnSpans(ctx, tx, wants, out)
}

// fillFromOwnSpans gives each turn the roles its root lacks, from its own spans, and the rows that can hold its
// reasoning, from all of them.
func (s textScope) fillFromOwnSpans(ctx context.Context, tx db.TenantTx, wants []turnWant, out []turnFound) error {
	var firsts, lasts, all []turnSpans
	for i, w := range wants {
		spans := ownSpansOf(w)
		if len(spans.SpanIDs) > 0 && out[i].prompt.empty() {
			firsts = append(firsts, spans)
		}
		if len(spans.SpanIDs) > 0 && out[i].answer.empty() {
			lasts = append(lasts, spans)
		}
		spans.SpanIDs = append([]string{w.view.SpanID}, spans.SpanIDs...)
		all = append(all, spans)
	}
	prompts, err := s.fallback(ctx, tx, firsts, semconv.TextInput, true)
	if err != nil {
		return err
	}
	answers, err := s.fallback(ctx, tx, lasts, semconv.TextOutput, false)
	if err != nil {
		return err
	}
	thinkingKeys := append(slices.Clone(semconv.TextKeys(semconv.TextOutput)), reasoningKey)
	thinking, err := s.thinkingRows(ctx, tx, all, thinkingKeys, semconv.EventTextKeys(semconv.TextOutput))
	if err != nil {
		return err
	}
	for i, w := range wants {
		if r := prompts[w.view.Ref]; len(r) > 0 {
			out[i].prompt = ownRole(r, semconv.TextInput)
		}
		if r := answers[w.view.Ref]; len(r) > 0 {
			out[i].answer = ownRole(r, semconv.TextOutput)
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

// ownRole is the text of a role among the rows of the own spans: that of the span of the first row.
func ownRole(rows []textRow, role semconv.TextRole) found {
	span := rows[0].SpanID
	var mine []textRow
	for _, r := range rows {
		if r.SpanID == span {
			mine = append(mine, r)
		}
	}
	return pickRole(bySpan(mine)[span], role)
}

// latestRows keeps the rows of the latest copy of each (span, key), in the order they come. Of the event texts of a span
// only the last event is kept: the earlier ones are history, and the reasoning of a turn is that of its answer.
func latestRows(rows []textRow) []*textRow {
	type spanKey struct{ span, key string }
	keyOf := func(r textRow) spanKey { return spanKey{r.SpanID, semconv.NormalizeKey(r.Key)} }
	newest := map[spanKey]int64{}
	for _, r := range rows {
		if seq, ok := newest[keyOf(r)]; !ok || r.Seq > seq {
			newest[keyOf(r)] = r.Seq
		}
	}
	lastEvent := map[string]int32{}
	for _, r := range rows {
		if r.Location == ingest.LocationEvent && r.Seq == newest[keyOf(r)] {
			lastEvent[r.SpanID] = max(lastEvent[r.SpanID], r.Position)
		}
	}
	var out []*textRow
	for i := range rows {
		r := &rows[i]
		current := r.Seq == newest[keyOf(*r)]
		if current && (r.Location != ingest.LocationEvent || r.Position == lastEvent[r.SpanID]) {
			out = append(out, r)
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
		shown = append(shown, w.shown...)
	}
	keys, patterns, eventKeys := roleKeys(semconv.TextInput, semconv.TextOutput)
	keys = append([]string{ingest.OmittedTextKey, ingest.StatusMessageKey}, keys...)
	stored, err := s.rowsBySpan(ctx, tx, traceIDs, spanIDs, keys, patterns, eventKeys)
	if err != nil {
		return nil, err
	}
	items, err := s.readItemRows(ctx, tx, traceIDs, shown)
	if err != nil {
		return nil, err
	}
	perSpan := map[string][]textRow{}
	for _, r := range stored {
		perSpan[r.TraceID+"-"+r.SpanID] = append(perSpan[r.TraceID+"-"+r.SpanID], r)
	}
	out := make([]turnTextRows, len(wants))
	for i, w := range wants {
		out[i] = items
		out[i].root = perSpan[w.view.TraceID+"-"+w.view.SpanID]
		for _, c := range w.calls {
			out[i].callRows = append(out[i].callRows, perSpan[w.view.TraceID+"-"+c.SpanID]...)
		}
	}
	return out, nil
}

// readItemRows reads the texts of the items shown and the omitted markers of their spans.
func (s textScope) readItemRows(ctx context.Context, tx db.TenantTx, traceIDs []string, shown []itemPair) (turnTextRows, error) {
	var out turnTextRows
	if len(shown) == 0 {
		return out, nil
	}
	seqs, pairs := itemKeyPairs(shown)
	rows, err := s.rowsByPair(ctx, tx, traceIDs, seqs, pairs, maxItemRows+1)
	if err != nil {
		return out, err
	}
	out.itemsCut = len(rows) > maxItemRows
	out.itemRows = rows[:min(len(rows), maxItemRows)]
	out.markers, err = s.markers(ctx, tx, traceIDs, seqs, ingest.OmittedTextKey)
	return out, err
}
