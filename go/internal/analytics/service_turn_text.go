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
	store, days, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return TurnText{}, false, err
	}
	scope := textScope{env: env, traceID: view.TraceID, liveFrom: liveFrom}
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
	prompt, answer, err := scope.rootRoles(ctx, tx, view, every, rows)
	if err != nil {
		return TurnText{}, false, err
	}
	shownCalls := foundCalls(calls, shown, rows)
	// The question and the answer take the response budget first (and the model calls they may come from), then the tools.
	loaded := &textLoad{values: map[int64]string{}, fetched: map[int64]bool{}, left: maxResponseTextBytes}
	if err := scope.add(ctx, tx, loaded, append(prompt.rows(), answer.rows()...)); err != nil {
		return TurnText{}, false, err
	}
	if err := scope.modelCallFallback(ctx, tx, view, every, &prompt, &answer, loaded); err != nil {
		return TurnText{}, false, err
	}
	if err := scope.add(ctx, tx, loaded, callCandidates(shownCalls)); err != nil {
		return TurnText{}, false, err
	}
	values, fetched := loaded.values, loaded.fetched
	show := func(f found) TextValue { return textView(f, values, fetched) }
	out := TurnText{
		StoreText: store, RetentionDays: days, Prompt: show(prompt), Answer: show(answer),
		ToolCalls: make([]ToolCallText, len(shownCalls)), ToolCallsTruncated: len(every) > maxTextCalls,
	}
	for i, c := range shownCalls {
		t := ToolCallText{ToolCallID: c.id, Input: show(c.in), Output: show(c.out), Error: show(c.errText), Items: make([]ItemText, len(c.items))}
		for j, it := range c.items {
			t.Items[j] = ItemText{Rank: it.rank, Content: show(it.f)}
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
		out[i].in.plain, out[i].out.plain = plainTool, plainTool
		if t != nil {
			out[i].errText = found{row: pickText(t.keyed, []string{ingest.StatusMessageKey})}
		}
	}
	return out
}

// rootRoles is the prompt and the answer of the turn: the root span's, else those of the turn's own spans.
func (s textScope) rootRoles(ctx context.Context, tx db.TenantTx, view TurnView, every []*DetailSpan, rows turnTextRows) (prompt, answer found, err error) {
	callSpans := callSpanIDs(every)
	rootTexts := bySpan(rows.root)[view.SpanID]
	own := ownLlmSpans(view.Trace, view.SpanID, callSpans)
	if prompt, err = s.rolePick(ctx, tx, rootTexts, semconv.TextInput, own, pickFirst); err != nil {
		return prompt, answer, err
	}
	answer, err = s.rolePick(ctx, tx, rootTexts, semconv.TextOutput, own, pickLast)
	prompt.plain, answer.plain = plainQuestion, plainAnswer
	return prompt, answer, err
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

// readRows reads the rows a turn shows: the root's inputs and outputs, those of the calls shown, the item texts and the
// omitted markers of the spans that returned items.
func (s textScope) readRows(ctx context.Context, tx db.TenantTx, view TurnView, calls []*DetailSpan, shown []itemPair) (turnTextRows, error) {
	var out turnTextRows
	var err error
	keys, patterns, eventKeys := roleKeys(semconv.TextInput, semconv.TextOutput)
	rootKeys := append([]string{ingest.OmittedTextKey}, keys...)
	if out.root, err = s.rowsBySpan(ctx, tx, []string{view.SpanID}, rootKeys, patterns, eventKeys); err != nil {
		return out, err
	}
	if len(calls) > 0 {
		ids := make([]string, len(calls))
		for i, c := range calls {
			ids[i] = c.SpanID
		}
		callKeys := append([]string{ingest.OmittedTextKey, ingest.StatusMessageKey}, keys...)
		if out.callRows, err = s.rowsBySpan(ctx, tx, ids, callKeys, patterns, eventKeys); err != nil {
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

// pickEnd says which end of the own spans a role is read from.
type pickEnd int

const (
	pickFirst pickEnd = iota // the first input
	pickLast                 // the last output
)

// rolePick is the text of a role of the turn: the root's, else the first input (or the last output) of its own spans.
func (s textScope) rolePick(ctx context.Context, tx db.TenantTx, root *spanRows, role semconv.TextRole, own []string, end pickEnd) (found, error) {
	if f := pickRole(root, role); f.row != nil || len(f.parts) > 0 {
		f.ownSpans = true
		return f, nil
	}
	return s.modelCallText(ctx, tx, role, own, end)
}

// modelCallText is the first input (or the last output) of the model calls own.
func (s textScope) modelCallText(ctx context.Context, tx db.TenantTx, role semconv.TextRole, own []string, end pickEnd) (found, error) {
	if len(own) == 0 {
		return found{}, nil
	}
	rows, err := s.fallback(ctx, tx, own, role, end == pickFirst)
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
	return pickRole(bySpan(mine)[span], role), nil
}

// callSpanIDs is the span ids of calls.
func callSpanIDs(calls []*DetailSpan) map[string]bool {
	ids := map[string]bool{}
	for _, c := range calls {
		ids[c.SpanID] = true
	}
	return ids
}

// maxModelCallTries is how many model calls are tried, last first, to find one whose output has text.
const maxModelCallTries = 8

// textLoad is the values read for a response so far: the values by row id, the ids of the rows read and the bytes of the
// response budget left.
type textLoad struct {
	values  map[int64]string
	fetched map[int64]bool
	left    int64
}

// add reads the values of rows that fit in the budget left.
func (s textScope) add(ctx context.Context, tx db.TenantTx, l *textLoad, rows []*textRow) error {
	ids, left := fitBudget(liveRows(rows), l.left)
	more, err := s.values(ctx, tx, sortedIDs(ids))
	if err != nil {
		return err
	}
	l.left = left
	maps.Copy(l.values, more)
	maps.Copy(l.fetched, ids)
	return nil
}

// useModelCalls replaces the prompt and the answer that hold no user or assistant text with those of the turn's model calls
// (the first call's input; the output of the last call that has text), when those hold the text. The values of what it
// reads are added to l.
func (s textScope) useModelCalls(ctx context.Context, tx db.TenantTx, own []string, prompt, answer *found, l *textLoad) error {
	for _, t := range []struct {
		f     *found
		role  semconv.TextRole
		end   pickEnd
		tries int
	}{{prompt, semconv.TextInput, pickFirst, 1}, {answer, semconv.TextOutput, pickLast, maxModelCallTries}} {
		if !t.f.ownSpans || holdsPlain(*t.f, l.values) {
			continue
		}
		next, err := s.callWithText(ctx, tx, own, t.role, t.end, t.tries, t.f.plain, l)
		if err != nil {
			return err
		}
		if next.row != nil || len(next.parts) > 0 {
			*t.f = next
		}
	}
	return nil
}

// callWithText is the text of a role of the model calls own that holds the text of kind: the first call's (or the last
// one's), or, when it holds none, the next one's, up to tries calls; empty when none does.
func (s textScope) callWithText(ctx context.Context, tx db.TenantTx, own []string, role semconv.TextRole, end pickEnd, tries int, kind plainKind, l *textLoad) (found, error) {
	remaining := slices.Clone(own)
	for range tries {
		next, err := s.modelCallText(ctx, tx, role, remaining, end)
		if err != nil || (next.row == nil && len(next.parts) == 0) {
			return found{}, err
		}
		next.plain = kind
		if err := s.add(ctx, tx, l, next.rows()); err != nil {
			return found{}, err
		}
		if holdsPlain(next, l.values) {
			return next, nil
		}
		span := next.row
		if span == nil {
			span = next.parts[0].row
		}
		remaining = slices.DeleteFunc(remaining, func(id string) bool { return id == span.SpanID })
	}
	return found{}, nil
}

// modelCallFallback is useModelCalls when the turn span's own prompt or answer holds no user or assistant text (an empty
// object, empty args, null): the turn's model calls hold it.
func (s textScope) modelCallFallback(ctx context.Context, tx db.TenantTx, view TurnView, every []*DetailSpan, prompt, answer *found, l *textLoad) error {
	if (!prompt.ownSpans || holdsPlain(*prompt, l.values)) && (!answer.ownSpans || holdsPlain(*answer, l.values)) {
		return nil
	}
	return s.useModelCalls(ctx, tx, ownLlmSpans(view.Trace, view.SpanID, callSpanIDs(every)), prompt, answer, l)
}

// callCandidates is every row the shown tool calls need a value of.
func callCandidates(calls []callFound) []*textRow {
	var candidates []*textRow
	for _, c := range calls {
		candidates = append(candidates, c.in.rows()...)
		candidates = append(candidates, c.out.rows()...)
		candidates = append(candidates, c.errText.rows()...)
		for _, it := range c.items {
			candidates = append(candidates, it.f.row)
		}
	}
	return candidates
}
