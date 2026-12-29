package analytics

import (
	"context"
	"maps"
	"slices"
	"unicode/utf8"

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
	// need is the rows the question needs of an input that is more than a budget holds, asked the bytes of the question,
	// and stored the input as it is.
	need   []*textRow
	asked  int
	stored found
	// read is the values of the input already read, by row id.
	read map[int64]string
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
	all, err := scope.findTexts(ctx, tx, []turnWant{want}, maxResponseTextBytes)
	if err != nil {
		return TurnText{}, false, err
	}
	f := all[0]
	// The original view shows the stored input, so nothing of it is read ahead.
	if original && f.need != nil {
		f.prompt, f.need, f.read = f.stored, nil, nil
	}
	shown, err := scope.turnValues(ctx, tx, []turnFound{f})
	if err != nil {
		return TurnText{}, false, err
	}
	show := shown[0]
	show.original = original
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
	out := ToolCallText{ToolCallID: c.id, Input: s.tool(c.in), Output: s.tool(c.out), Error: s.text(c.errText), Items: make([]ItemText, len(c.items))}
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
	callTexts := bySpan(rows.callRows)
	perCall := map[string][]itemFound{}
	for _, it := range shown {
		perCall[it.callID] = append(perCall[it.callID], itemFound{rank: it.rank, f: rows.item(it)})
	}
	out := make([]callFound, len(calls))
	for i, c := range calls {
		t := callTexts[c.SpanID]
		out[i] = callFound{id: c.SpanID, in: pickTool(t, semconv.TextInput), out: pickTool(t, semconv.TextOutput), items: perCall[c.SpanID]}
		if t != nil {
			out[i].errText = found{row: pickText(t.keyed, []string{ingest.StatusMessageKey})}
		}
	}
	return out
}

type itemFound struct {
	rank int
	f    found
}

// findTexts finds the texts of these turns, in the same number of reads however many they are.
func (s textScope) findTexts(ctx context.Context, tx db.TenantTx, wants []turnWant, budget int64) ([]turnFound, error) {
	rows, err := s.readRows(ctx, tx, wants)
	if err != nil {
		return nil, err
	}
	out := make([]turnFound, len(wants))
	for i, w := range wants {
		out[i].calls, out[i].items = foundCalls(w.calls, w.shown, rows[i]), foundContext(w.context.items, rows[i])
		root := bySpan(rows[i].root)[w.view.SpanID]
		out[i].prompt, out[i].answer = pickRole(root, semconv.TextInput), pickRole(root, semconv.TextOutput)
	}
	if err := s.fillFromOwnSpans(ctx, tx, wants, out); err != nil {
		return nil, err
	}
	if err := s.settlePrompts(ctx, tx, out, budget); err != nil {
		return nil, err
	}
	// After the prompts, which set what was read of each turn.
	return out, s.settleAnswers(ctx, tx, out)
}

// dumpPrefixChars is how much of the value of a turn span is read to tell whether it is a message dump.
const dumpPrefixChars = 64 * 1024

// settleAnswers gives each step turn whose model call only called tools the raw value of its turn span as its answer,
// unless that value is a framework message dump. It reads the value outside the budget of the response, so that it takes
// of it only when it is the answer. A dump is told from the start of the value; only one whose start does not tell is
// read whole.
func (s textScope) settleAnswers(ctx context.Context, tx db.TenantTx, out []turnFound) error {
	calls, err := s.toolOnlySteps(ctx, tx, out)
	if err != nil {
		return err
	}
	undecided, err := s.answerFromTurnSpan(ctx, tx, out, calls, dumpPrefixChars)
	if err != nil {
		return err
	}
	_, err = s.answerFromTurnSpan(ctx, tx, out, undecided, 0)
	return err
}

// answerFromTurnSpan gives these turns the raw value of their turn span as their answer, unless it is a message dump.
// Of each value it reads the first chars characters, all with 0, and returns the turns that need more of theirs.
func (s textScope) answerFromTurnSpan(ctx context.Context, tx db.TenantTx, out []turnFound, turns []int, chars int) (undecided []int, err error) {
	var rows []*textRow
	ids, limits := map[int64]bool{}, map[int64]int{}
	for _, i := range turns {
		for _, r := range liveRows(out[i].answer.otherwise.rows()) {
			rows, ids[r.ID] = append(rows, r), true
			if chars > 0 {
				limits[r.ID] = chars
			}
		}
	}
	values, _, err := s.values(ctx, tx, rows, ids, limits, false)
	if err != nil {
		return nil, err
	}
	for _, i := range turns {
		other := *out[i].answer.otherwise
		value, ok := values[other.row.ID]
		cut := chars > 0 && utf8.RuneCountInString(value) >= chars
		switch {
		case ok && isMessageDump(value, cut || other.row.Truncated):
		case cut:
			undecided = append(undecided, i)
		default:
			out[i].answer = other
		}
	}
	return undecided, nil
}

// toolOnlySteps is the step turns that have a raw value of their turn span and whose own model call only called tools.
func (s textScope) toolOnlySteps(ctx context.Context, tx db.TenantTx, out []turnFound) ([]int, error) {
	var steps []int
	var rows []*textRow
	ids := map[int64]bool{}
	for i, f := range out {
		if f.answer.otherwise != nil {
			own := liveRows(f.answer.rows())
			steps, rows = append(steps, i), append(rows, own...)
			maps.Copy(ids, withinBudget(own, maxResponseTextBytes))
		}
	}
	values, _, err := s.values(ctx, tx, rows, ids, nil, false)
	if err != nil {
		return nil, err
	}
	// What was read of the calls is not read again for the response.
	for _, i := range steps {
		if out[i].read == nil {
			out[i].read = map[int64]string{}
		}
		maps.Copy(out[i].read, ownValues(values, out[i].answer.rows()))
	}
	show := shownTexts{values: values, fetched: ids}
	return slices.DeleteFunc(steps, func(i int) bool { return !show.onlyCalls(out[i].answer) }), nil
}

// settlePrompts keeps, of the texts that can be the input of each turn, the one the question comes from, and says what
// to read of one that is more than a budget holds. It reads values only for turns with more than one text or with such
// an input.
func (s textScope) settlePrompts(ctx context.Context, tx db.TenantTx, out []turnFound, budget int64) error {
	searches := map[int]*search{}
	for i, f := range out {
		if f.prompt.next != nil || overBudget(f.prompt, budget) {
			q := newSearch(f.prompt, budget)
			searches[i] = &q
		}
	}
	for len(searches) > 0 {
		show, err := s.readSearches(ctx, tx, searches)
		if err != nil {
			return err
		}
		for i, q := range searches {
			if q.done(show, budget) {
				out[i].ask(show, *q, budget)
				delete(searches, i)
			}
		}
	}
	return nil
}

// readSearches reads the values each search looks at, all at once.
func (s textScope) readSearches(ctx context.Context, tx db.TenantTx, searches map[int]*search) (shownTexts, error) {
	var rows []*textRow
	ids := map[int64]bool{}
	for _, q := range searches {
		read, _ := tailOf(q.at, q.tail)
		for _, r := range liveRows(read.rows()) {
			rows, ids[r.ID] = append(rows, r), true
		}
	}
	values, _, err := s.values(ctx, tx, rows, ids, nil, false)
	return shownTexts{values: values, fetched: ids}, err
}

// turnValues is what a response reads of each turn: the whole values of the rows its budget takes, those the search of
// its input has read taken from that, the others read, all at once. A turn sees only its own values: a row can be read
// further for one turn than for another.
func (s textScope) turnValues(ctx context.Context, tx db.TenantTx, turns []turnFound) ([]shownTexts, error) {
	out := make([]shownTexts, len(turns))
	var rows []*textRow
	missing := map[int64]bool{}
	for i, f := range turns {
		live, ids := f.fetched()
		out[i] = shownTexts{fetched: ids}
		rows = append(rows, live...)
		for id := range ids {
			if _, ok := f.read[id]; !ok {
				missing[id] = true
			}
		}
	}
	values, _, err := s.values(ctx, tx, rows, missing, nil, false)
	if err != nil {
		return nil, err
	}
	for i, f := range turns {
		out[i].values = map[int64]string{}
		for id := range out[i].fetched {
			if value, ok := f.read[id]; ok {
				out[i].values[id] = value
			} else if value, ok := values[id]; ok {
				out[i].values[id] = value
			}
		}
	}
	return out, nil
}

// ownValues is the values of these rows.
func ownValues(values map[int64]string, rows []*textRow) map[int64]string {
	out := map[int64]string{}
	for _, r := range rows {
		if r == nil {
			continue
		}
		if value, ok := values[r.ID]; ok {
			out[r.ID] = value
		}
	}
	return out
}

// ask keeps the text a search chose as the input of the turn. Of one that is more than a budget holds, the message of
// the person and what follows it are read before anything else, when the question itself fits.
func (f *turnFound) ask(s shownTexts, q search, budget int64) {
	chosen := q.at
	chosen.next = nil
	f.prompt, f.stored = chosen, chosen
	read, _ := tailOf(chosen, q.tail)
	if !overBudget(chosen, budget) {
		f.read = ownValues(s.values, chosen.rows())
		return
	}
	if marked(read) || !s.hasValue(read) {
		return
	}
	question := s.side(read, semconv.TextInput).question()
	if question.lost != nil || int64(len(question.text)) > budget {
		return
	}
	// A list kept on one row: the row itself is cut to what was read.
	if len(read.parts) == 0 {
		f.prompt = read
	}
	f.need, f.asked, f.read = liveRows(read.rows()), len(question.text), ownValues(s.values, read.rows())
}

// promptRows is the rows read for the question.
func (f turnFound) promptRows() []*textRow {
	if f.need != nil {
		return f.need
	}
	return f.prompt.rows()
}

// fetched is the rows of a turn whose values a response reads, and their ids: those that fit its budget. Where the input
// alone does not, only what the question needs of it is read, and it takes what the question itself takes.
func (f turnFound) fetched() (rows []*textRow, ids map[int64]bool) {
	if f.need == nil {
		rows = liveRows(f.rows())
		return rows, withinBudget(rows, maxResponseTextBytes)
	}
	rest := f
	rest.prompt = found{}
	rows = liveRows(rest.rows())
	ids = withinBudget(rows, int64(maxResponseTextBytes-f.asked))
	for _, r := range f.need {
		ids[r.ID] = true
	}
	return append(rows, f.need...), ids
}

// fillFromOwnSpans chooses, for each turn whose span does not settle a role, between its text and that of its own spans
// (see chooseSide), and gives each turn the rows that can hold its reasoning.
func (s textScope) fillFromOwnSpans(ctx context.Context, tx db.TenantTx, wants []turnWant, out []turnFound) error {
	var firsts, lasts, all []turnSpans
	for i, w := range wants {
		spans := ownSpansOf(w)
		out[i].asStep(w.view, spans)
		// Only a plain raw value settles the question without being read.
		if len(spans.SpanIDs) > 0 && out[i].prompt.rank != rankRawText {
			firsts = append(firsts, spans)
		}
		if len(spans.SpanIDs) > 0 && needsOwn(out[i].answer) {
			lasts = append(lasts, spans)
		}
		spans.SpanIDs = append([]string{w.view.SpanID}, spans.SpanIDs...)
		all = append(all, spans)
	}
	prompts, err := s.sideRows(ctx, tx, firsts, semconv.TextInput, true, allMessages)
	if err != nil {
		return err
	}
	answers, err := s.sideRows(ctx, tx, lasts, semconv.TextOutput, false, allMessages)
	if err != nil {
		return err
	}
	thinking, err := s.thinkingRows(ctx, tx, all)
	if err != nil {
		return err
	}
	for i, w := range wants {
		out[i].prompt = chooseSide(out[i].prompt, ownRole(prompts[w.view.Ref], semconv.TextInput))
		out[i].answer = chooseSide(out[i].answer, ownAnswer(w, answers[w.view.Ref], out[i].answer))
		for _, r := range thinking[w.view.Ref] {
			out[i].thinking = append(out[i].thinking, &r)
		}
	}
	return nil
}

// asStep puts the texts of the turn span in the order they have in a step turn, when the turn is one (see isStep).
func (f *turnFound) asStep(view TurnView, own turnSpans) {
	if isStep(view, own) {
		f.prompt, f.answer = stepTexts(f.prompt), stepTexts(f.answer)
	}
}

// ownAnswer is the output of the turn's own span among its rows (see stepAnswer).
func ownAnswer(w turnWant, rows []textRow, root found) found {
	out := ownRole(rows, semconv.TextOutput)
	if isStep(w.view, ownSpansOf(w)) {
		return stepAnswer(out, root)
	}
	return out
}

// ownSpansOf is the LLM calls of a turn outside its tool calls.
func ownSpansOf(w turnWant) turnSpans {
	calls := map[string]bool{}
	for _, c := range w.every {
		calls[c.SpanID] = true
	}
	return turnSpans{Turn: w.view.Ref, TraceID: w.view.TraceID, SpanIDs: ownLlmSpans(w.view.Trace, w.view.SpanID, calls)}
}

// ownRole is the text of a role among the rows of one span.
func ownRole(rows []textRow, role semconv.TextRole) found {
	if len(rows) == 0 {
		return found{}
	}
	return pickRole(bySpan(rows)[rows[0].SpanID], role)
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
	keys, patterns, eventKeys := roleKeys(semconv.TextInput, semconv.TextOutput)
	keys = append([]string{ingest.OmittedTextKey, ingest.StatusMessageKey, reasoningKey}, keys...)
	stored, err := s.rowsBySpan(ctx, tx, traceIDs, spanIDs, keys, patterns, eventKeys)
	if err != nil {
		return nil, err
	}
	items, err := s.readItemRows(ctx, tx, traceIDs, shown, maxItemRows*len(wants))
	if err != nil {
		return nil, err
	}
	perSpan := map[string][]textRow{}
	for _, r := range stored {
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
	rows, cut, err := s.rowsByPair(ctx, tx, traceIDs, seqs, pairs, limit)
	if err != nil {
		return out, err
	}
	markers, err := s.markers(ctx, tx, traceIDs, seqs, ingest.OmittedTextKey)
	if err != nil {
		return out, err
	}
	out.cut = cut
	out.bySeq = bySeqKey(slices.Concat(rows, markers))
	return out, nil
}
