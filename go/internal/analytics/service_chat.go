package analytics

import (
	"context"
	"maps"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ReadChat is one page of a conversation as a chat; NOT_FOUND when the environment has no such conversation, turn or
// trace with a turn.
func (s *Service) ReadChat(ctx context.Context, c tenant.Context, environmentID string, q ChatQuery) (out Chat, err error) {
	named := 0
	for _, v := range []string{q.ConversationRef, q.TurnRef, q.TraceID} {
		if v != "" {
			named++
		}
	}
	if named != 1 {
		return Chat{}, apierr.NewValidation([]apierr.ValidationIssue{{
			Path: []any{"conversationRef"}, Message: "Give exactly one of conversationRef, turnRef or traceId",
		}})
	}
	// A service key has no scores of its own: its empty user id matches none.
	var byPerson *string
	if q.OwnScores {
		byPerson = &c.UserID
	}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		thread, err := loadChatThread(ctx, tx, env, q)
		if err != nil {
			return err
		}
		out, err = s.readChatPage(ctx, tx, env, thread, q, byPerson)
		return err
	})
	return out, err
}

// chatThread is every turn of a chat, in order, before any text is read.
type chatThread struct {
	conversationRef, title *string
	turns                  []TurnView
	// open is the ref of the turn the chat was opened at; empty for a chat opened by its conversation.
	open string
}

// loadChatThread is the chat q names: the whole conversation, or the one turn that has none.
func loadChatThread(ctx context.Context, tx db.TenantTx, env db.Environment, q ChatQuery) (chatThread, error) {
	if q.ConversationRef != "" {
		notFound := apierr.New(apierr.NotFound, "Conversation not found")
		key, ok, err := findConversationKey(ctx, tx, env, q.ConversationRef)
		if err != nil {
			return chatThread{}, err
		}
		if !ok {
			return chatThread{}, notFound
		}
		thread, err := loadConversationThread(ctx, tx, env, key)
		if err == nil && len(thread.turns) == 0 {
			err = notFound
		}
		return thread, err
	}
	view, err := loadOpenTurn(ctx, tx, env, q)
	if err != nil {
		return chatThread{}, err
	}
	if view.ConversationKey == nil {
		return chatThread{turns: []TurnView{*view}, open: view.Ref}, nil
	}
	thread, err := loadConversationThread(ctx, tx, env, *view.ConversationKey)
	thread.open = view.Ref
	return thread, err
}

// loadOpenTurn is the turn of q.TurnRef, or the first turn of q.TraceID.
func loadOpenTurn(ctx context.Context, tx db.TenantTx, env db.Environment, q ChatQuery) (*TurnView, error) {
	if q.TurnRef != "" {
		return requireTurn(ctx, tx, env, q.TurnRef)
	}
	traces, err := loadDetailTraces(ctx, tx, env, []string{q.TraceID})
	if err != nil {
		return nil, err
	}
	if t, ok := traces[q.TraceID]; ok {
		if views := turnViewsOf(t); len(views) > 0 {
			return &views[0], nil
		}
	}
	return nil, apierr.New(apierr.NotFound, "Trace not found")
}

// loadConversationThread is the turns of a conversation, as listConversationTurns orders them.
func loadConversationThread(ctx context.Context, tx db.TenantTx, env db.Environment, key string) (chatThread, error) {
	traceIDs, err := loadTracesOfKeys(ctx, tx, env, []string{key})
	if err != nil {
		return chatThread{}, err
	}
	traces, err := loadDetailTraces(ctx, tx, env, traceIDs[key])
	if err != nil {
		return chatThread{}, err
	}
	thread := chatThread{turns: turnsOfConversation(key, traceIDs[key], traces), title: titleOfConversation(key, traceIDs[key], traces)}
	if len(thread.turns) > 0 {
		thread.conversationRef = thread.turns[0].ConversationRef
	}
	return thread, nil
}

// chatPage is the turns of a page with what was read of them.
type chatPage struct {
	wants []turnWant
	found []turnFound
	// limits is how far the value of each row is read (see TextValues).
	limits map[int64]int
	// sizes is the bytes the chat sends of each row, at most.
	sizes map[int64]int
}

// readChatPage reads the texts of the turns of one page, and only of those.
func (s *Service) readChatPage(ctx context.Context, tx db.TenantTx, env db.Environment, thread chatThread, q ChatQuery, byPerson *string) (Chat, error) {
	refs := make([]string, len(thread.turns))
	for i, t := range thread.turns {
		refs[i] = t.Ref
	}
	from, to, backward, ok := chatRange(refs, thread.open, q.Cursor, q.Limit)
	if !ok {
		return Chat{}, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"cursor"}, Message: "Invalid cursor"}})
	}
	store, days, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil {
		return Chat{}, err
	}
	if !ok {
		return Chat{}, apierr.New(apierr.NotFound, "Conversation not found")
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	page, err := scope.readPage(ctx, tx, thread.turns[from:to])
	if err != nil {
		return Chat{}, err
	}
	sizes, err := scope.turnSizes(ctx, tx, &page)
	if err != nil {
		return Chat{}, err
	}
	first, end := pageWithinBytes(sizes, backward)
	from, to = from+first, from+end
	page.wants, page.found = page.wants[first:end], page.found[first:end]

	out := Chat{
		ConversationRef: thread.conversationRef, Title: thread.title, TurnCount: len(thread.turns), StoreText: store, RetentionDays: days,
	}
	if len(thread.turns) > 0 {
		out.Agent = agentRefOfTurn(thread.turns[0])
	}
	for _, t := range thread.turns {
		if t.Turn.EndUser != nil {
			out.PrincipalRef = t.Turn.EndUser
			break
		}
	}
	out.PrevCursor, out.NextCursor = chatCursors(refs, from, to)
	book, err := s.book(ctx, tx, env)
	if err != nil {
		return Chat{}, err
	}
	out.Cost = costOfConversation(thread.turns, book)
	if out.Turns, err = s.chatTurns(ctx, tx, scope, page, from, book, byPerson); err != nil {
		return Chat{}, err
	}
	return out, nil
}

// readPage finds the texts of these turns and of the items that reached the model in each, at most chatChunksPerTurn, so
// that no turn of a page takes the place of another.
func (s textScope) readPage(ctx context.Context, tx db.TenantTx, views []TurnView) (chatPage, error) {
	deliveries, err := loadDeliveries(ctx, tx, s.env, views)
	if err != nil {
		return chatPage{}, err
	}
	page := chatPage{wants: make([]turnWant, len(views))}
	for i, v := range views {
		page.wants[i] = wantOf(v, nil)
		_, retrievals := chatCalls(page.wants[i].calls, deliveries[i])
		page.wants[i].context = deliveries[i].contextOf(deliveries[i].received(retrievals), contextLimits{chatChunksPerCall, chatChunksPerTurn})
	}
	page.found, err = s.findTexts(ctx, tx, page.wants, chatPageBytes)
	return page, err
}

// chatTurns reads the values of the page and draws its turns; from is the place of the first in the conversation.
func (s *Service) chatTurns(ctx context.Context, tx db.TenantTx, scope textScope, page chatPage, from int, book modelprices.Book,
	byPerson *string,
) ([]ChatTurnRow, error) {
	fetched := map[int64]bool{}
	var read []*textRow
	for _, f := range page.found {
		ids, _ := turnBudget(f, page.sizes)
		maps.Copy(fetched, ids)
		read = append(read, sentRows(f)...)
	}
	values, _, err := scope.values(ctx, tx, read, fetched, page.limits, false)
	if err != nil {
		return nil, err
	}
	items, err := loadShownItems(ctx, tx, scope.env, page.found)
	if err != nil {
		return nil, err
	}
	titles, err := loadSourceTitles(ctx, tx, scope.env, sourceIDsOf(items))
	if err != nil {
		return nil, err
	}
	show := shownTexts{values: values, fetched: fetched, limits: page.limits}
	traceIDs := make([]string, len(page.wants))
	for i, w := range page.wants {
		traceIDs[i] = w.view.TraceID
	}
	scores, err := s.scores.TracesScores(ctx, tx, scope.env, traceIDs, byPerson)
	if err != nil {
		return nil, err
	}
	out := make([]ChatTurnRow, len(page.wants))
	for i, w := range page.wants {
		out[i] = ChatTurnRow{ChatTurnFields: chatTurnOf(scope.env.EnvironmentID, w, page.found[i], items[i], titles, show), Cost: costOfTurn(w.view, book)}
		out[i].Seq = from + i + 1
		out[i].Scores, out[i].ScoresTruncated = scores[w.view.TraceID].Items, scores[w.view.TraceID].Truncated
	}
	return out, nil
}

// sourceIDsOf is the declared source ids of the items of the page.
func sourceIDsOf(turns [][]shownItem) []string {
	var ids []string
	for _, items := range turns {
		for _, item := range items {
			if id := item.Declared[declaredSourceID]; id != "" {
				ids = append(ids, id)
			}
		}
	}
	return uniqueStrings(ids)
}

// chatTurnOf is one turn of the chat, without its place and its scores.
func chatTurnOf(environmentID string, w turnWant, f turnFound, items []shownItem, titles map[string]string,
	show shownTexts,
) ChatTurnFields {
	v := w.view
	out := ChatTurnFields{
		TurnRef: v.Ref, TraceID: v.TraceID, TraceRef: wire.StableRef(environmentID, v.TraceID),
		StartedAt: isoPtr(v.Turn.StartedAt), EndedAt: isoPtr(v.Turn.EndedAt), Status: shownStatus(&v.Turn.Status, v.Turn.EndedAt),
		Model: v.Turn.Model, Question: chatText(show.question(f.prompt), chatMessageRunes),
		Answer: chatText(show.answer(f.answer), chatMessageRunes), Thinking: chatText(show.thinking(f.thinking), chatThinkingRunes),
		ToolCalls: []ChatToolCall{}, ToolCallsTruncated: len(w.every) > maxTextCalls, Chunks: make([]ChatChunk, len(items)), ChunksTruncated: w.context.cut,
	}
	texts := map[string]callFound{}
	for _, c := range f.calls {
		texts[c.id] = c
	}
	logical, _ := chatCalls(w.calls, w.context.delivery)
	tool := func(rows []*DetailSpan, pick func(callFound) found, plain func(found) TextValue) ChatText {
		return chatText(plain(firstFound(rows, texts, pick)), chatToolRunes)
	}
	for _, c := range logical {
		if !c.tool {
			continue
		}
		named := c.rows[0]
		out.ToolCalls = append(out.ToolCalls, ChatToolCall{
			ToolCallID: named.SpanID, SpanRef: wire.StableRef(environmentID, v.TraceID, named.SpanID),
			ReceivedAt: wire.ISO(named.ReceivedAt), Name: shownCallName(named), InTools: slices.ContainsFunc(c.rows, isToolCallSpan),
			Status: shownStatus(named.ToolStatus, named.EndedAt),
			Input:  tool(c.rows, func(t callFound) found { return t.in }, show.tool),
			Output: tool(c.rows, func(t callFound) found { return t.out }, show.tool),
			Error:  tool(c.rows, func(t callFound) found { return t.errText }, show.text),
		})
	}
	for i, item := range items {
		c := item.at.call
		position, total := w.context.delivery.placeInCall(item.at)
		out.Chunks[i] = ChatChunk{
			ToolCallID: c.SpanID, Rank: item.at.rank, Position: position, CallItems: total, SpanRef: wire.StableRef(environmentID, v.TraceID, c.SpanID),
			ReceivedAt: wire.ISO(c.ReceivedAt), Kind: item.Kind, ItemRef: item.ItemRef,
			SourceID: declaredValue(item.Declared, declaredSourceID), DataSource: declaredValue(item.Declared, declaredDataSource),
			SourceName: chunkSourceName(item.ItemRow, titles), Score: item.Score,
			Text: chatText(show.text(item.f), chatChunkRunes),
		}
	}
	return out
}

// sentText is a row the chat reads and how far: a negative limit keeps whole a value that can be messages in JSON.
type sentText struct {
	row   *textRow
	limit int
}

// textsOfTurn is the rows of one turn whose values the chat reads, in the order the budget of a page takes them, and the
// number of texts the turn shows.
func textsOfTurn(f turnFound) (texts []sentText, shown int) {
	take := func(r *textRow, limit int) {
		if r != nil && r.Live {
			texts = append(texts, sentText{r, limit})
		}
	}
	// One character more than is shown tells that a text was cut.
	message, thinking, tool, chunk := -(chatMessageRunes + 1), -(chatThinkingRunes + 1), -(chatToolRunes + 1), chatChunkRunes+1
	failure := chatToolRunes + 1
	for _, r := range f.promptRows() {
		take(r, message)
	}
	for _, r := range f.answer.rows() {
		take(r, message)
	}
	for _, r := range f.thinking {
		take(r, thinking)
	}
	// The question, the answer and the thinking.
	shown = 3
	for _, c := range f.calls {
		// The input and the result are read whole when they can be text parts in JSON, like the messages.
		for _, r := range slices.Concat(c.in.rows(), c.out.rows()) {
			take(r, tool)
		}
		for _, r := range c.errText.rows() {
			take(r, failure)
		}
		shown += 3
	}
	for _, it := range f.items {
		take(it.f.row, chunk)
	}
	return texts, shown + len(f.items)
}

// sentRows is the rows of one turn whose values the chat reads.
func sentRows(f turnFound) []*textRow {
	texts, _ := textsOfTurn(f)
	rows := make([]*textRow, len(texts))
	for i, t := range texts {
		rows[i] = t.row
	}
	return rows
}

// turnSizes counts in the database what each turn of the page sends, and keeps on the page how far each row is read.
func (s textScope) turnSizes(ctx context.Context, tx db.TenantTx, page *chatPage) ([]int, error) {
	page.limits = map[int64]int{}
	ids := map[int64]bool{}
	var read []*textRow
	for _, f := range page.found {
		texts, _ := textsOfTurn(f)
		read = append(read, sentRows(f)...)
		for _, t := range texts {
			// The first use of a row decides how far it is read.
			if !ids[t.row.ID] {
				ids[t.row.ID], page.limits[t.row.ID] = true, t.limit
			}
		}
	}
	var err error
	if _, page.sizes, err = s.values(ctx, tx, read, ids, page.limits, true); err != nil {
		return nil, err
	}
	out := make([]int, len(page.found))
	for i, f := range page.found {
		_, out[i] = turnBudget(f, page.sizes)
	}
	return out, nil
}

// turnBudget is the rows of one turn whose values the chat reads, and the bytes the turn adds to a response: each text
// counts the bytes that are sent of it, and past chatPageBytes the texts of a turn are not shown.
func turnBudget(f turnFound, sizes map[int64]int) (fetched map[int64]bool, size int) {
	texts, shown := textsOfTurn(f)
	fetched = map[int64]bool{}
	// The rows the question needs are read whatever they weigh: only the question is sent.
	if f.need != nil {
		size = f.asked
		for _, r := range f.need {
			fetched[r.ID] = true
		}
	}
	for _, t := range texts {
		if sent := sizes[t.row.ID]; !fetched[t.row.ID] && size+sent <= chatPageBytes {
			size += sent
			fetched[t.row.ID] = true
		}
	}
	// What a text costs on the wire besides its value.
	return fetched, size + shown*chatTextOverhead
}

// chatCall is one logical tool call of a turn: its rows, the one that names it first.
type chatCall struct {
	rows []*DetailSpan
	// tool is whether the chat shows it as a call: a tool, or a retrieval that returned no item. A selection step is none.
	tool bool
}

// chatCalls are the logical calls of a turn, and the calls that returned items: of each logical call the first row that
// returned some.
func chatCalls(calls []*DetailSpan, delivery turnDelivery) (logical []chatCall, retrievals []*DetailSpan) {
	keys, groups := groupCalls(calls)
	for _, k := range keys {
		rows := groups[k]
		named := namedRow(rows)
		rows = append([]*DetailSpan{named}, slices.DeleteFunc(slices.Clone(rows), func(r *DetailSpan) bool { return r == named })...)
		at := slices.IndexFunc(rows, delivery.returnedItems)
		if at >= 0 {
			retrievals = append(retrievals, rows[at])
		}
		silent := at < 0 && !slices.ContainsFunc(rows, isSelectionStep)
		logical = append(logical, chatCall{rows: rows, tool: silent || slices.ContainsFunc(rows, isToolCallSpan)})
	}
	return logical, retrievals
}

// firstFound is the first row of the calls that has the text pick reads; no row when none has it.
func firstFound(rows []*DetailSpan, texts map[string]callFound, pick func(callFound) found) found {
	for _, r := range rows {
		if f := pick(texts[r.SpanID]); !f.empty() {
			return f
		}
	}
	return found{}
}
