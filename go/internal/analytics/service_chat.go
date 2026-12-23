package analytics

import (
	"context"
	"maps"
	"slices"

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
		view, err := loadTurn(ctx, tx, env, q.TurnRef)
		if err == nil && view == nil {
			err = apierr.New(apierr.NotFound, "Turn not found")
		}
		return view, err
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
	items map[string][]ItemRow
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
	sizes := make([]int, len(page.found))
	for i, f := range page.found {
		_, sizes[i] = turnBudget(f)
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
	if out.Turns, err = s.chatTurns(ctx, tx, scope, page, from, byPerson); err != nil {
		return Chat{}, err
	}
	return out, nil
}

// readPage finds the texts of these turns and reads their items once.
func (s textScope) readPage(ctx context.Context, tx db.TenantTx, views []TurnView) (chatPage, error) {
	// One more than the chat shows tells whether a call returned more.
	items, err := loadItems(ctx, tx, s.env, readCalls(views), chatChunksPerCall+1)
	if err != nil {
		return chatPage{}, err
	}
	page := chatPage{wants: make([]turnWant, len(views)), items: items}
	for i, v := range views {
		_, retrievals := chatCalls(wantOf(v, nil).calls, items)
		page.wants[i] = wantOf(v, shownOfTurn(retrievals, items))
	}
	page.found, err = s.findTexts(ctx, tx, page.wants)
	return page, err
}

// shownOfTurn is the items of one turn the chat shows: of each call whose items the model received the first ones, and
// no more than chatChunksPerTurn in all, so that no turn of a page takes the place of another.
func shownOfTurn(retrievals []*DetailSpan, items map[string][]ItemRow) map[string][]ItemRow {
	out := map[string][]ItemRow{}
	room := chatChunksPerTurn
	for _, c := range retrievals {
		rows := items[c.SpanID]
		out[c.SpanID] = rows[:min(len(rows), chatChunksPerCall, room)]
		room -= len(out[c.SpanID])
	}
	return out
}

// chatTurns reads the values of the page and draws its turns; from is the place of the first in the conversation.
func (s *Service) chatTurns(ctx context.Context, tx db.TenantTx, scope textScope, page chatPage, from int, byPerson *string) ([]ChatTurn, error) {
	fetched := map[int64]bool{}
	for _, f := range page.found {
		rows, _ := turnBudget(f)
		maps.Copy(fetched, rows)
	}
	values, err := scope.values(ctx, tx, sortedIDs(fetched))
	if err != nil {
		return nil, err
	}
	titles, err := loadSourceTitles(ctx, tx, scope.env, sourceIDsOf(page))
	if err != nil {
		return nil, err
	}
	show := shownTexts{values: values, fetched: fetched}
	traceIDs := make([]string, len(page.wants))
	for i, w := range page.wants {
		traceIDs[i] = w.view.TraceID
	}
	scores, err := s.scores.TracesScores(ctx, tx, scope.env, traceIDs, byPerson)
	if err != nil {
		return nil, err
	}
	out := make([]ChatTurn, len(page.wants))
	for i, w := range page.wants {
		out[i] = chatTurnOf(scope.env.EnvironmentID, w, page.found[i], page.items, titles, show)
		out[i].Seq = from + i + 1
		out[i].Scores, out[i].ScoresTruncated = scores[w.view.TraceID].Items, scores[w.view.TraceID].Truncated
	}
	return out, nil
}

// sourceIDsOf is the declared source ids of the items of the page.
func sourceIDsOf(page chatPage) []string {
	var ids []string
	for _, w := range page.wants {
		for _, c := range w.calls {
			for _, item := range page.items[c.SpanID] {
				if id := item.Declared[declaredSourceID]; id != "" {
					ids = append(ids, id)
				}
			}
		}
	}
	return uniqueStrings(ids)
}

// chatTurnOf is one turn of the chat, without its place and its scores.
func chatTurnOf(environmentID string, w turnWant, f turnFound, items map[string][]ItemRow, titles map[string]string,
	show shownTexts,
) ChatTurn {
	v := w.view
	out := ChatTurn{
		TurnRef: v.Ref, TraceID: v.TraceID, TraceRef: wire.StableRef(environmentID, v.TraceID),
		StartedAt: isoPtr(v.Turn.StartedAt), EndedAt: isoPtr(v.Turn.EndedAt), Status: shownStatus(&v.Turn.Status, v.Turn.EndedAt),
		Model: v.Turn.Model, Question: chatText(show.question(f.prompt), chatMessageRunes),
		Answer: chatText(show.answer(f.answer), chatMessageRunes), Thinking: chatText(show.thinking(f.thinking), chatThinkingRunes),
		ToolCalls: []ChatToolCall{}, ToolCallsTruncated: len(w.every) > maxTextCalls, Chunks: []ChatChunk{},
	}
	texts := map[string]callFound{}
	for _, c := range f.calls {
		texts[c.id] = c
	}
	logical, retrievals := chatCalls(w.calls, items)
	tool := func(rows []*DetailSpan, pick func(callFound) found) ChatText {
		return chatText(show.text(firstFound(rows, texts, pick)), chatToolRunes)
	}
	for _, c := range logical {
		if !c.tool {
			continue
		}
		named := c.rows[0]
		out.ToolCalls = append(out.ToolCalls, ChatToolCall{
			ToolCallID: named.SpanID, Name: callNameOf(named), Status: shownStatus(named.ToolStatus, named.EndedAt),
			Input:  tool(c.rows, func(t callFound) found { return t.in }),
			Output: tool(c.rows, func(t callFound) found { return t.out }),
			Error:  tool(c.rows, func(t callFound) found { return t.errText }),
		})
	}
	for _, c := range retrievals {
		found := texts[c.SpanID].items
		out.ChunksTruncated = out.ChunksTruncated || len(items[c.SpanID]) > len(found)
		// The items found are the first of the call, in the order they were read.
		for i, item := range items[c.SpanID][:len(found)] {
			out.Chunks = append(out.Chunks, ChatChunk{
				ToolCallID: c.SpanID, Rank: item.Rank, SourceName: chunkSourceName(item, titles), Score: item.Score,
				Text: chatText(show.text(found[i].f), chatChunkRunes),
			})
		}
	}
	return out
}

// turnBudget is the rows of one turn whose values the chat reads, and the bytes the turn adds to a response: each text
// counts what is sent of it, not what is stored, and past chatPageBytes the texts of a turn are not shown.
func turnBudget(f turnFound) (fetched map[int64]bool, size int) {
	fetched = map[int64]bool{}
	take := func(r *textRow, limit int) {
		if r == nil || !r.Live || fetched[r.ID] {
			return
		}
		if sent := int(min(r.Bytes, wire.Int32(limit))); size+sent <= chatPageBytes {
			size += sent
			fetched[r.ID] = true
		}
	}
	take(f.prompt.row, chatMessageRunes)
	take(f.answer.row, chatMessageRunes)
	for _, r := range f.thinking {
		take(r, chatThinkingRunes)
	}
	// The question, the answer and the thinking.
	texts := 3
	for _, c := range f.calls {
		take(c.in.row, chatToolRunes)
		take(c.out.row, chatToolRunes)
		take(c.errText.row, chatToolRunes)
		for _, it := range c.items {
			take(it.f.row, chatChunkRunes)
		}
		texts += 3 + len(c.items)
	}
	// What a text costs on the wire besides its value.
	return fetched, size + texts*chatTextOverhead
}

// chatCall is one logical tool call of a turn: its rows, the one that names it first.
type chatCall struct {
	rows []*DetailSpan
	// tool is whether the chat shows it as a call: a tool, or a retrieval that returned no item.
	tool bool
}

// chatCalls are the logical calls of a turn, and the calls whose items the model received: of each logical call the
// first row that returned some, without those a rerank replaced.
func chatCalls(calls []*DetailSpan, items map[string][]ItemRow) (logical []chatCall, retrievals []*DetailSpan) {
	keys, groups := groupCalls(calls)
	for _, k := range keys {
		rows := groups[k]
		named := namedRow(rows)
		rows = append([]*DetailSpan{named}, slices.DeleteFunc(slices.Clone(rows), func(r *DetailSpan) bool { return r == named })...)
		at := slices.IndexFunc(rows, func(r *DetailSpan) bool { return len(items[r.SpanID]) > 0 })
		if at >= 0 {
			retrievals = append(retrievals, rows[at])
		}
		logical = append(logical, chatCall{rows: rows, tool: at < 0 || slices.ContainsFunc(rows, isToolCallSpan)})
	}
	return logical, receivedCalls(retrievals, items)
}

// firstFound is the first row of the calls that has the text pick reads; no row when none has it.
func firstFound(rows []*DetailSpan, texts map[string]callFound, pick func(callFound) found) found {
	for _, r := range rows {
		if f := pick(texts[r.SpanID]); f.row != nil {
			return f
		}
	}
	return found{}
}
