package main

import (
	"fmt"
	"math"
)

const (
	agentService = "trix-agent"
	apiService   = "trix-api"
	mcpService   = "orders-mcp"
)

// turnPlan is a turn of a conversation; fail makes its tool ("tool") or the whole turn ("turn") fail.
type turnPlan struct {
	topic string
	fail  string
}

// conversationPlan says when a conversation starts, who talks and what they ask.
type conversationPlan struct {
	day int
	// at is the hour of the day, decimal.
	at    float64
	user  string
	title string
	turns []turnPlan
}

// plan is the 25 conversations, by day: a peak of seven on day 4, and a quiet day 6.
var plan = []conversationPlan{
	{0, 8.7, "ana.ruiz", "Vacation days", []turnPlan{{"vac_days", ""}, {"vac_request", ""}}},
	{0, 10.2, "luis.marin", "Training budget", []turnPlan{{"training", ""}}},
	{0, 15.1, "marta.vidal", "Order status", []turnPlan{{"order", ""}}},
	{1, 9.5, "ana.ruiz", "Weekly remote work", []turnPlan{{"remote_work", ""}}},
	{1, 11.8, "luis.marin", "Laptop will not boot", []turnPlan{{"support", ""}, {"ticket", ""}}},
	{1, 16.3, "marta.vidal", "Travel expenses", []turnPlan{{"expenses", ""}}},
	{2, 8.2, "ana.ruiz", "Vacation this year", []turnPlan{{"vac_days", ""}, {"vac_request", ""}}},
	{2, 12.0, "marta.vidal", "Critical incident", []turnPlan{{"support", ""}}},
	{2, 17.6, "luis.marin", "First contact", []turnPlan{{"hello", ""}}},
	{3, 9.0, "ana.ruiz", "Delayed order", []turnPlan{{"order", ""}, {"order", ""}, {"customer_service", ""}}},
	{3, 10.7, "luis.marin", "Purchases and approvals", []turnPlan{{"procurement", ""}}},
	{3, 13.3, "marta.vidal", "Data breach", []turnPlan{{"breaches", ""}, {"password", ""}}},
	{3, 16.8, "luis.marin", "Remote work questions", []turnPlan{{"order", ""}, {"remote_work", "turn"}}},
	{4, 8.1, "ana.ruiz", "Corporate password", []turnPlan{{"password", ""}}},
	{4, 8.5, "marta.vidal", "Order 48215", []turnPlan{{"order", ""}, {"ticket", "tool"}}},
	{4, 9.3, "luis.marin", "Vacation and training", []turnPlan{{"vac_days", ""}, {"remote_work", ""}, {"training", ""}}},
	{4, 10.2, "ana.ruiz", "Broken device", []turnPlan{{"support", ""}, {"ticket", "tool"}}},
	{4, 11.5, "marta.vidal", "Customer service", []turnPlan{{"customer_service", ""}, {"order", ""}, {"order", ""}, {"breaches", ""}}},
	{4, 13.0, "luis.marin", "Expenses and purchases", []turnPlan{{"expenses", ""}, {"procurement", ""}}},
	{4, 15.8, "ana.ruiz", "Several HR questions", []turnPlan{{"vac_request", ""}, {"training", ""}, {"remote_work", ""}, {"expenses", ""}, {"support", ""}, {"procurement", ""}}},
	{5, 9.0, "marta.vidal", "Shipment not updating", []turnPlan{{"order", ""}, {"customer_service", ""}}},
	{5, 11.3, "luis.marin", "Critical support", []turnPlan{{"support", ""}, {"ticket", ""}}},
	{5, 14.5, "ana.ruiz", "Order statuses", []turnPlan{{"order", ""}}},
	{6, 7.2, "marta.vidal", "Vacation", []turnPlan{{"vac_days", ""}}},
	{6, 8.1, "luis.marin", "Morning orders", []turnPlan{{"order", ""}, {"order", ""}}},
}

// turnState is the state shared by the turns: how many times each topic was asked, and how many orders, tickets and
// MCP calls were used.
type turnState struct {
	asked   map[string]int
	orders  int
	tickets int
	pairs   int
}

// turnCtx is what the spans of one turn share.
type turnCtx struct {
	rng          *rng
	index        *ingestion
	state        *turnState
	traceID      string
	rootID       string
	agentID      string
	conversation string
	user         string
	title        string
}

// lapse is a duration in ms with a long tail: now and then a call is several times slower.
func lapse(r *rng, low, high int) float64 {
	base := r.intIn(low, high)
	if r.next() < 0.05 {
		return float64(base * 4)
	}
	return float64(base)
}

// intRange is an inclusive range of integers.
type intRange struct {
	low, high int
}

// tokenUsage is the tokens of a model call.
func tokenUsage(r *rng, input, output intRange) attrs {
	in := r.intIn(input.low, input.high)
	out := r.intIn(output.low, output.high)
	return attrs{
		"ctxflow.llm.tokens.input":  whole(in),
		"ctxflow.llm.tokens.output": whole(out),
	}
}

// newSpan is a span of the turn with a fresh id.
func (c *turnCtx) newSpan(service, parentSpanID, name string, kind int, startMs, endMs float64, a attrs) span {
	return span{
		service:      service,
		traceID:      c.traceID,
		spanID:       c.rng.hex(16),
		parentSpanID: parentSpanID,
		name:         name,
		kind:         kind,
		startMs:      startMs,
		endMs:        endMs,
		attrs:        a,
	}
}

func (c *turnCtx) llmSpan(model string, startMs, endMs float64, usage attrs, fail *failure) span {
	s := c.newSpan(agentService, c.agentID, "chat "+model, kindClient, startMs, endMs, attrs{
		"ctxflow.llm.operation": text("chat"),
		"ctxflow.llm.model":     text(model),
		"ctxflow.llm.provider":  text("openai"),
	}.plus(usage))
	if fail != nil {
		return s.failedWith(*fail)
	}
	return s
}

// dbSpan is a database call of service under parentSpanID.
func (c *turnCtx) dbSpan(service, parentSpanID string, startMs, endMs float64, operation, target string) span {
	return c.newSpan(service, parentSpanID, operation+" "+target, kindClient, startMs, endMs, dbAttrs(operation, target))
}

// dbAttrs are the attributes of a call to the PostgreSQL database of the company.
func dbAttrs(operation, target string) attrs {
	return attrs{
		"ctxflow.call.protocol":  text("db"),
		"ctxflow.call.system":    text("postgresql"),
		"ctxflow.call.operation": text(operation),
		"ctxflow.call.target":    text(target),
		"ctxflow.call.host":      text("db.altamira.example"),
		"ctxflow.call.port":      whole(5432),
	}
}

// callResult is the spans of a call and the time it ends.
type callResult struct {
	spans []span
	endMs float64
}

// retrievedChunk is a chunk the search returned.
type retrievedChunk struct {
	id       string
	text     string
	hash     string
	score    float64
	metadata string
}

// retrieve looks up the chunks of the search in the revision of each document that the index served.
func (c *turnCtx) retrieve(items []chunkRef, startMs float64) []retrievedChunk {
	chunks := make([]retrievedChunk, len(items))
	for rank, ref := range items {
		doc := docOf(ref.docID)
		version := servedVersion(doc, c.index, startMs)
		chunkText := ""
		if ref.position < len(version.chunks) {
			chunkText = version.chunks[ref.position]
		}
		// Each operation is a separate float64 so that no compiler fuses them.
		drop := float64(float64(rank) * 0.09)
		noise := float64(c.rng.next() * 0.04)
		score := math.Round(float64(0.93-drop-noise)*1000) / 1000
		chunks[rank] = retrievedChunk{
			id:    chunkID(doc, ref.position),
			text:  chunkText,
			hash:  textHash(chunkText),
			score: score,
			metadata: encode(object{
				{"ctxflow.source_id", str(doc.id)},
				{"ctxflow.source_title", str(doc.title)},
				{"ctxflow.source_version", str(version.label)},
				{"ctxflow.source_hash", str(sourceHash(doc, version))},
			}),
		}
	}
	return chunks
}

// itemAttrs are the parallel lists of chunks under the keys of a received or passed-on list.
func itemAttrs(chunks []retrievedChunk, ids, hashes, scores, metadata string) attrs {
	idList := make([]string, len(chunks))
	hashList := make([]string, len(chunks))
	scoreList := make([]float64, len(chunks))
	metadataList := make([]string, len(chunks))
	for i, chunk := range chunks {
		idList[i], hashList[i], scoreList[i], metadataList[i] = chunk.id, chunk.hash, chunk.score, chunk.metadata
	}
	return attrs{ids: textList(idList), hashes: textList(hashList), scores: decimalList(scoreList), metadata: textList(metadataList)}
}

// selectionSpan is a step that received chunks and passed on kept, the way the SDK writes it.
func (c *turnCtx) selectionSpan(step selectionStep, received, kept []retrievedChunk, startMs, endMs float64) span {
	a := itemAttrs(kept, "ctxflow.retrieval.item_ids", "ctxflow.retrieval.item_hashes",
		"ctxflow.retrieval.item_scores", "ctxflow.retrieval.item_metadata").plus(attrs{
		"ctxflow.tool.kind":      text("select"),
		"ctxflow.selection.name": text(step.name),
	})
	verifiable := make([]attrValue, len(kept))
	for i := range verifiable {
		verifiable[i] = boolValue(true)
	}
	a["ctxflow.retrieval.item_verifiable"] = attrValue{kind: kindList, items: verifiable}
	if step.reason != "" {
		a["ctxflow.selection.reason"] = text(step.reason)
	}
	if !step.silent {
		a = a.plus(itemAttrs(received, "ctxflow.selection.input_ids", "ctxflow.selection.input_hashes",
			"ctxflow.selection.input_scores", "ctxflow.selection.input_metadata"))
	}
	return c.newSpan(agentService, c.agentID, "retrieval.select", kindInternal, startMs, endMs, a)
}

// selectionSpans are the steps after a search, one after the other, each on what the one before passed on.
func (c *turnCtx) selectionSpans(steps []selectionStep, chunks []retrievedChunk, startMs float64) callResult {
	var spans []span
	cursor := startMs
	for _, step := range steps {
		kept := chunks[:min(step.keep, len(chunks))]
		endMs := cursor + lapse(c.rng, 40, 140)
		spans = append(spans, c.selectionSpan(step, chunks, kept, cursor, endMs))
		chunks, cursor = kept, endMs+4
	}
	if len(steps) > 0 {
		cursor -= 4
	}
	return callResult{spans, cursor}
}

// searchSpans is the search over the index: a retrieval tool call with the chunks it returned, and the steps after it.
func (c *turnCtx) searchSpans(spec *searchSpec, startMs float64) callResult {
	callID := c.rng.hex(16)
	endMs := startMs + lapse(c.rng, 90, 260)
	chunks := c.retrieve(spec.items, startMs)
	searchAttrs := itemAttrs(chunks, "ctxflow.retrieval.item_ids", "ctxflow.retrieval.item_hashes",
		"ctxflow.retrieval.item_scores", "ctxflow.retrieval.item_metadata").plus(attrs{
		"ctxflow.tool.kind":      text("retrieval"),
		"ctxflow.tool.name":      text("search_docs"),
		"ctxflow.tool.call_id":   text("call_" + callID),
		"ctxflow.data.operation": text("read"),
		"input.value":            text(spec.query),
	})
	for i, chunk := range chunks {
		searchAttrs[fmt.Sprintf("retrieval.documents.%d.document.content", i)] = text(chunk.text)
	}
	search := span{
		service:      agentService,
		traceID:      c.traceID,
		spanID:       callID,
		parentSpanID: c.agentID,
		name:         "search_docs",
		kind:         kindInternal,
		startMs:      startMs,
		endMs:        endMs,
		attrs:        searchAttrs,
	}
	query := c.dbSpan(agentService, callID, startMs+5, endMs-10, "SELECT", "kb_chunks")
	selected := c.selectionSpans(spec.steps, chunks, endMs+6)
	if len(spec.steps) > 0 {
		endMs = selected.endMs
	}
	return callResult{append([]span{search, query}, selected.spans...), endMs}
}

var orderTimeout = failure{"TimeoutError", "orders-mcp did not answer within 3 s"}

// orderSpans is the MCP tool get_order_status: the client call, its server twin, and the records it read.
func (c *turnCtx) orderSpans(startMs float64, failed bool, order *orderInfo) callResult {
	clientID := c.rng.hex(16)
	c.state.pairs++
	pair := fmt.Sprintf("sess-%s:%d", c.conversation[len(c.conversation)-6:], c.state.pairs)
	endMs := startMs + 3000
	if !failed {
		endMs = startMs + lapse(c.rng, 140, 420)
	}
	mcp := attrs{
		"ctxflow.call.protocol":  text("mcp"),
		"ctxflow.call.operation": text("tools/call"),
		"ctxflow.call.pair_id":   text(pair),
		"ctxflow.tool.name":      text("get_order_status"),
	}
	client := span{
		service:      agentService,
		traceID:      c.traceID,
		spanID:       clientID,
		parentSpanID: c.agentID,
		name:         "get_order_status",
		kind:         kindClient,
		startMs:      startMs,
		endMs:        endMs,
		attrs: mcp.plus(attrs{
			"ctxflow.tool.kind":            text("tool"),
			"ctxflow.call.server":          text(mcpService),
			"ctxflow.data.operation":       text("read"),
			"ctxflow.data.kind":            text("sql"),
			"ctxflow.data.source":          text("client.orders"),
			"ctxflow.data.record_ids":      textList([]string{order.id}),
			"ctxflow.data.record_versions": textList([]string{fmt.Sprintf("rev-%d", int(math.Floor(startMs/dayMs)))}),
			"ctxflow.data.row_count":       whole(1),
			"ctxflow.data.status":          text("OK"),
			"input.value":                  text(encode(object{{"order_id", str(order.id)}})),
		}),
	}
	serverID := c.rng.hex(16)
	serverEnd, queryEnd := endMs-10, endMs-25
	if failed {
		serverEnd, queryEnd = endMs-5, endMs-10
		client = client.failedWith(orderTimeout)
	}
	server := span{
		service:      mcpService,
		traceID:      c.traceID,
		spanID:       serverID,
		parentSpanID: clientID,
		name:         "tools/call get_order_status",
		kind:         kindServer,
		startMs:      startMs + 12,
		endMs:        serverEnd,
		attrs:        mcp.plus(attrs{"ctxflow.tool.kind": text("tool")}),
	}
	if failed {
		server = server.failedWithMessage(orderTimeout.message)
	}
	query := c.dbSpan(mcpService, serverID, startMs+25, queryEnd, "SELECT", "orders")
	return callResult{[]span{client, server, query}, endMs}
}

var helpdeskDown = failure{"HTTPStatusError", "helpdesk API answered 503 Service Unavailable"}

// ticketSpans is the local tool create_ticket, which calls the helpdesk API and sometimes fails.
func (c *turnCtx) ticketSpans(startMs float64, failed bool, ticket string) callResult {
	callID := c.rng.hex(16)
	endMs := startMs + 2600
	if !failed {
		endMs = startMs + lapse(c.rng, 380, 900)
	}
	toolAttrs := attrs{
		"ctxflow.tool.kind":      text("tool"),
		"ctxflow.tool.name":      text("create_ticket"),
		"ctxflow.tool.call_id":   text("call_" + callID),
		"ctxflow.data.operation": text("write"),
	}
	statusCode := 201
	if failed {
		statusCode = 503
	} else {
		toolAttrs["output.value"] = text(encode(object{{"ticket", str(ticket)}}))
	}
	tool := span{
		service:      agentService,
		traceID:      c.traceID,
		spanID:       callID,
		parentSpanID: c.agentID,
		name:         "create_ticket",
		kind:         kindInternal,
		startMs:      startMs,
		endMs:        endMs,
		attrs:        toolAttrs,
	}
	call := c.newSpan(agentService, callID, "POST /api/tickets", kindClient, startMs+15, endMs-10, httpCall(
		"helpdesk.altamira.example", "POST", "/api/tickets", statusCode, "/api/tickets"))
	if failed {
		tool = tool.failedWith(helpdeskDown)
		call = call.failedWithMessage(helpdeskDown.message)
	}
	return callResult{[]span{tool, call}, endMs}
}

// httpCall is the attributes of an HTTP client call to a company service.
func httpCall(host, method, target string, statusCode int, template string) attrs {
	status := "ok"
	if statusCode >= 500 {
		status = "error"
	}
	a := attrs{
		"ctxflow.call.protocol":    text("http"),
		"ctxflow.call.operation":   text(method),
		"ctxflow.call.scheme":      text("https"),
		"ctxflow.call.host":        text(host),
		"ctxflow.call.port":        whole(443),
		"ctxflow.call.target":      text(target),
		"ctxflow.call.status_code": whole(statusCode),
		"ctxflow.call.status":      text(status),
	}
	if template != "" {
		a["ctxflow.call.target_template"] = text(template)
	}
	return a
}

// providerOverloaded is the provider error of the turn that fails.
var providerOverloaded = failure{"APIStatusError", "model provider answered 529 overloaded"}

// callPlan says which calls a topic needs and whether its tool fails.
type callPlan struct {
	failTool bool
	order    *orderInfo
	ticket   string
}

// callSpans are the spans of the search and tool calls a topic needs, one after the other.
func (c *turnCtx) callSpans(spec topicSpec, startMs float64, what callPlan) callResult {
	var spans []span
	cursor := startMs
	var steps []func() callResult
	if spec.search != nil {
		steps = append(steps, func() callResult { return c.searchSpans(spec.search, cursor) })
	}
	if what.order != nil {
		steps = append(steps, func() callResult { return c.orderSpans(cursor, what.failTool, what.order) })
	}
	if spec.tool == "ticket" {
		steps = append(steps, func() callResult { return c.ticketSpans(cursor, what.failTool, what.ticket) })
	}
	for _, step := range steps {
		found := step()
		spans = append(spans, found.spans...)
		cursor = found.endMs + 6
	}
	return callResult{spans, cursor}
}

// answerSpan is the LLM span that writes the answer; when the turn fails it ends in the provider error.
func (c *turnCtx) answerSpan(model string, startMs float64, fail bool) span {
	if fail {
		return c.llmSpan(model, startMs, startMs+4200, attrs{}, &providerOverloaded)
	}
	endMs := startMs + lapse(c.rng, 900, 2400)
	return c.llmSpan(model, startMs, endMs, tokenUsage(c.rng, intRange{700, 2600}, intRange{70, 280}), nil)
}

// turnSpans is the spans between the API root and the agent: the plan call, the tool calls and the answer.
func (c *turnCtx) turnSpans(spec topicSpec, plan turnPlan, startMs float64, calls callPlan) callResult {
	hasTool := spec.search != nil || spec.tool != ""
	cursor := startMs + 8
	planEnd := cursor + lapse(c.rng, 380, 880)
	output := intRange{60, 180}
	if hasTool {
		output = intRange{18, 60}
	}
	body := []span{c.llmSpan(spec.model, cursor, planEnd, tokenUsage(c.rng, intRange{420, 900}, output), nil)}
	cursor = planEnd + 6
	found := c.callSpans(spec, cursor, calls)
	body = append(body, found.spans...)
	cursor = found.endMs
	if hasTool || plan.fail == "turn" {
		last := c.answerSpan(spec.model, cursor, plan.fail == "turn")
		body = append(body, last)
		cursor = last.endMs
	}
	return callResult{body, cursor}
}

// takeOrder picks the next order the MCP tool answers about, when the topic uses it.
func takeOrder(state *turnState, spec topicSpec) *orderInfo {
	if spec.tool != "order" {
		return nil
	}
	order := &orders[state.orders%len(orders)]
	state.orders++
	return order
}

// takeTicket opens the next ticket id, when the topic creates one and its tool works.
func takeTicket(state *turnState, spec topicSpec, failTool bool) string {
	if spec.tool != "ticket" || failTool {
		return ""
	}
	state.tickets++
	return fmt.Sprintf("TCK-%d", 3100+state.tickets)
}

// emitTurn returns the spans of one turn and the time it ends.
func (c *turnCtx) emitTurn(spec topicSpec, plan turnPlan, question string, startMs float64) ([]span, float64) {
	failTurn := plan.fail == "turn"
	failTool := plan.fail == "tool"
	calls := callPlan{failTool: failTool, order: takeOrder(c.state, spec), ticket: takeTicket(c.state, spec, failTool)}
	answer := spec.answer(answerContext{
		served: func(docID string) string { return servedVersion(docOf(docID), c.index, startMs).label },
		order:  calls.order,
		ticket: calls.ticket,
	})
	body := c.turnSpans(spec, plan, startMs, calls)
	endMs := body.endMs + 10
	agentAttrs := attrs{
		"ctxflow.agent.operation":    text("invoke"),
		"ctxflow.agent.name":         text("trix"),
		"ctxflow.agent.id":           text("trix"),
		"ctxflow.conversation.id":    text(c.conversation),
		"ctxflow.conversation.title": text(c.title),
		"ctxflow.end_user.id":        text(c.user),
		"input.value":                text(question),
	}
	statusCode := 200
	if !failTurn {
		agentAttrs["output.value"] = text(answer)
	} else {
		statusCode = 500
	}
	agent := span{
		service:      agentService,
		traceID:      c.traceID,
		spanID:       c.agentID,
		parentSpanID: c.rootID,
		name:         "invoke_agent trix",
		kind:         kindInternal,
		startMs:      startMs + 4,
		endMs:        endMs - 3,
		attrs:        agentAttrs,
	}
	root := span{
		service: apiService,
		traceID: c.traceID,
		spanID:  c.rootID,
		name:    "POST /v1/chat",
		kind:    kindServer,
		startMs: startMs,
		endMs:   endMs,
		attrs: attrs{
			"ctxflow.call.protocol":        text("http"),
			"ctxflow.call.operation":       text("POST"),
			"ctxflow.call.target":          text("/v1/chat"),
			"ctxflow.call.target_template": text("/v1/chat"),
			"ctxflow.call.status_code":     whole(statusCode),
		},
	}
	if failTurn {
		agent = agent.failedWith(providerOverloaded)
		root = root.failedWithMessage(providerOverloaded.message)
	}
	return append([]span{root, agent}, body.spans...), endMs
}

// conversationSpans returns the spans of every conversation of the plan, in the order of the plan.
func conversationSpans(r *rng, index *ingestion) []span {
	var spans []span
	state := &turnState{asked: map[string]int{}}
	for _, conv := range plan {
		conversation := "conv-" + r.hex(10)
		at := float64(conv.day)*dayMs + conv.at*hourMs
		for _, turn := range conv.turns {
			spec := topics[turn.topic]
			count := state.asked[turn.topic]
			state.asked[turn.topic] = count + 1
			ctx := &turnCtx{
				rng:          r,
				index:        index,
				state:        state,
				traceID:      r.hex(32),
				rootID:       r.hex(16),
				agentID:      r.hex(16),
				conversation: conversation,
				user:         conv.user,
				title:        conv.title,
			}
			turnSpans, end := ctx.emitTurn(spec, turn, spec.questions[count%len(spec.questions)], at)
			spans = append(spans, turnSpans...)
			at = end + float64(r.intIn(50, 170)*1000)
		}
	}
	return spans
}
