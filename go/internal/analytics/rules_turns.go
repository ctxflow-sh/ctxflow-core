package analytics

import (
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The turns of a trace, the conversations they form, the logical calls of a turn and the omissions of a turn: pure
// functions of spans already read.

const (
	// unnamedTool is the stored name of a tool call that names no tool.
	unnamedTool = "unknown"
	// retrievalSpan is the name of the generic retrieval span.
	retrievalSpan = "retrieval"
	// maxItemsPerCall is the context items returned per tool call; more set `contextItemsTruncated`.
	maxItemsPerCall = 200
	// topicsShown is the names kept per list of a conversation's topics.
	topicsShown = 2
	// maxTracesPerLoad is the most traces one load of spans reads: the callers narrow to a page first.
	maxTracesPerLoad = 100
)

// DetailSpan is a latest span version with the columns the turn readers use: the labelling ones and what a page shows.
type DetailSpan struct {
	trace.LabelSpan
	ID                int64
	Seq               int64
	ReceivedAt        time.Time
	Name              string
	ServiceName       *string
	ConversationTitle *string
	ToolName          *string
	PipelineName      *string
	StepKind          *string
	StepAttempt       *int32
	StepStatus        *string
	ToolSide          *string
	ToolRemote        *bool
	ToolStatus        *string
	ToolServer        *string
	ToolDeclaredOp    *string
	PairID            *string
	// The operation columns (HTTP, database and MCP calls) and the record write marker.
	AppProtocol        *string
	AppSide            *string
	AppOperation       *string
	AppScheme          *string
	AppHost            *string
	AppPort            *int32
	AppTarget          *string
	AppTargetTemplate  *string
	AppTemplateDerived *bool
	AppSystem          *string
	AppServer          *string
	AppStatusCode      *int32
	AppStatus          *string
	AppDeclaredOp      *string
	AppAccess          *string
	AppAccessBasis     *string
	AppProtocolCall    *bool
	ObsKind            *string
	ObsDataSource      *string
}

// DetailTrace is a trace of latest span versions with the labels the per-trace rules give them.
type DetailTrace struct {
	TraceID string
	// EnvironmentID is the scope of the conversation refs of the trace.
	EnvironmentID string
	Spans         []DetailSpan
	ByID          map[string]*DetailSpan
	Labels        trace.Labels
}

func newDetailTrace(environmentID, traceID string, spans []DetailSpan) *DetailTrace {
	labelSpans := make([]trace.LabelSpan, len(spans))
	byID := make(map[string]*DetailSpan, len(spans))
	for i := range spans {
		labelSpans[i] = spans[i].LabelSpan
		byID[spans[i].SpanID] = &spans[i]
	}
	return &DetailTrace{TraceID: traceID, EnvironmentID: environmentID, Spans: spans, ByID: byID, Labels: trace.LabelTrace(labelSpans)}
}

// TurnView is a turn of a trace with its ref and the conversation and agent it belongs to.
type TurnView struct {
	Ref     string
	TraceID string
	SpanID  string
	Trace   *DetailTrace
	Turn    trace.Turn
	// ConversationKey is the conversation label of the turn; nil when it names none.
	ConversationKey *string
	// ConversationRef is a hash of the environment and the key; nil when it names none.
	ConversationRef *string
	// AgentID is the agent id of the turn span; nil when it names none.
	AgentID *string
}

// turnViewsOf is the turns of a trace, in turn order.
func turnViewsOf(t *DetailTrace) []TurnView {
	out := make([]TurnView, len(t.Labels.Turns))
	for i, turn := range t.Labels.Turns {
		v := TurnView{
			Ref: trace.TurnRefOf(t.TraceID, turn.TurnSpanID), TraceID: t.TraceID, SpanID: turn.TurnSpanID,
			Trace: t, Turn: turn, ConversationKey: turn.Conversation.Value, AgentID: turn.Agent,
		}
		if v.ConversationKey != nil {
			ref := trace.ConversationRefOf(t.EnvironmentID, *v.ConversationKey)
			v.ConversationRef = &ref
		}
		out[i] = v
	}
	return out
}

// turnTime is the time of a turn as the lists order it: its start, else its end; nil sorts first.
func turnTime(v TurnView) *time.Time {
	if v.Turn.StartedAt != nil {
		return v.Turn.StartedAt
	}
	return v.Turn.EndedAt
}

// compareTurns is the order of the turns of a conversation: time at millisecond precision (a turn with none first),
// then ref.
func compareTurns(a, b TurnView) int {
	x, y := turnTime(a), turnTime(b)
	switch {
	case x == nil && y == nil:
	case x == nil:
		return -1
	case y == nil:
		return 1
	case x.UnixMilli() != y.UnixMilli():
		if x.UnixMilli() < y.UnixMilli() {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Ref, b.Ref)
}

// shownStatus reads a finished span with an `unset` status as `ok`; `error` and nil stay.
func shownStatus(status *string, endedAt *time.Time) *string {
	if status != nil && *status == "unset" && endedAt != nil {
		ok := "ok"
		return &ok
	}
	return status
}

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := wire.ISO(*t)
	return &s
}

// agentRefOf is an agent as the read API names it; the service falls back to the id.
func agentRefOf(id string, service, name *string) AgentRef {
	ref := AgentRef{ID: id, ServiceName: id, Name: name}
	if service != nil {
		ref.ServiceName = *service
	}
	return ref
}

// agentRefOfTurn is the agent of a turn from its turn span: its name, else its service.
func agentRefOfTurn(v TurnView) *AgentRef {
	if v.AgentID == nil {
		return nil
	}
	var service, name *string
	if s := v.Trace.ByID[v.Turn.TurnSpanID]; s != nil {
		service, name = s.ServiceName, s.AgentName
	}
	ref := agentRefOf(*v.AgentID, service, name)
	return &ref
}

// Tool calls of a turn ----------------------------------------------------------------------------------------------

func isToolSpan(s *DetailSpan) bool { return s.ToolName != nil || s.ToolKind != nil }

// callKindOf is the kind of a call, `tool` when the span says none.
func callKindOf(s *DetailSpan) string {
	if s.ToolKind != nil {
		return *s.ToolKind
	}
	return "tool"
}

// callNameOf is the name of a call, `unknown` when the span names none.
func callNameOf(s *DetailSpan) string {
	if s.ToolName != nil {
		return *s.ToolName
	}
	return unnamedTool
}

// isToolRowOf is the one definition of a tool row (not a generic retrieval span or a rerank): kind `tool`, or a
// retrieval with a name of its own.
func isToolRowOf(kind string, name *string) bool {
	return kind == "tool" || (kind == "retrieval" && name != nil && *name != retrievalSpan)
}

func isToolCallSpan(s *DetailSpan) bool { return isToolRowOf(callKindOf(s), s.ToolName) }

func microsOf(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	m := t.UnixMicro()
	return &m
}

func callSide(s *DetailSpan) string {
	if s.ToolSide != nil && *s.ToolSide == "server" {
		return "server"
	}
	return "client"
}

// logicalKeys is the logical call of each tool span (rows with one key are one call): see callKeys.
func logicalKeys(calls []*DetailSpan) map[string]string {
	rows := make([]pairRow, len(calls))
	for i, c := range calls {
		rows[i] = pairRow{
			SpanID: c.SpanID, ParentSpanID: c.ParentSpanID, Name: callNameOf(c), Side: callSide(c), PairID: c.PairID,
			Started: microsOf(c.StartedAt), Ended: microsOf(c.EndedAt),
		}
	}
	return callKeys(rows, "call:")
}

// callsOfTurn is the tool call spans of a turn, in order: the tool spans the labels assign to the turn.
func callsOfTurn(t *DetailTrace, turnSpanID string) []*DetailSpan {
	var out []*DetailSpan
	for i := range t.Spans {
		s := &t.Spans[i]
		if !isToolSpan(s) {
			continue
		}
		if l, ok := t.Labels.Spans[s.SpanID]; ok && l.Turn.Value != nil && *l.Turn.Value == turnSpanID {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return compareCalls(out[i], out[j]) < 0 })
	return out
}

// compareCalls is the order of the calls of a turn: start (none last), arrival, then span id.
func compareCalls(a, b *DetailSpan) int {
	x, y := startMilli(a), startMilli(b)
	if x != y {
		if x < y {
			return -1
		}
		return 1
	}
	if a.Seq != b.Seq {
		if a.Seq < b.Seq {
			return -1
		}
		return 1
	}
	return strings.Compare(a.SpanID, b.SpanID)
}

// noStartMilli is the sort key of a span with no start time: after every real one.
const noStartMilli int64 = 1<<62 - 1

func startMilli(s *DetailSpan) int64 {
	if s.StartedAt == nil {
		return noStartMilli
	}
	return s.StartedAt.UnixMilli()
}

// callFailed is whether the call span failed (the tool status, else the span status).
func callFailed(s *DetailSpan) bool {
	if s.ToolStatus != nil {
		return *s.ToolStatus == "error"
	}
	return s.Status == "error"
}

// Call pairing ------------------------------------------------------------------------------------------------------

// pairRow is a tool row as the pairing rule sees it. Times are epoch microseconds.
type pairRow struct {
	SpanID       string
	ParentSpanID *string
	Name         string
	Side         string
	PairID       *string
	Started      *int64
	Ended        *int64
}

func isParentOf(c, s pairRow) bool { return s.ParentSpanID != nil && c.SpanID == *s.ParentSpanID }

// containsServer is whether the client row c is a candidate twin of the server row s (same name, contains it in time).
func containsServer(c, s pairRow) bool {
	if c.Name != s.Name || c.SpanID == s.SpanID {
		return false
	}
	if c.Started == nil || c.Ended == nil || s.Started == nil || s.Ended == nil {
		return false
	}
	return *c.Started <= *s.Started && *c.Ended >= *s.Ended
}

// closerThan is whether the candidate c starts later than best (the tighter twin), ties by the smaller span id.
func closerThan(c pairRow, best *pairRow) bool {
	if best == nil {
		return true
	}
	if *c.Started == *best.Started {
		return c.SpanID < best.SpanID
	}
	return *c.Started > *best.Started
}

// transportHosts is the client transport rows, each with the span id of the client row it is part of.
func transportHosts(rows []pairRow) map[string]string {
	var clients []pairRow
	for _, r := range rows {
		if r.Side == "client" {
			clients = append(clients, r)
		}
	}
	out := map[string]string{}
	for _, t := range clients {
		if t.Name != unnamedTool {
			continue
		}
		for _, c := range clients {
			if isParentOf(c, t) {
				out[t.SpanID] = c.SpanID
				break
			}
		}
	}
	return out
}

// twinOf is the client row a server row with no pair id joins: its parent, else the tightest same-name row that
// contains it.
func twinOf(s pairRow, clients []pairRow) *pairRow {
	for i := range clients {
		if isParentOf(clients[i], s) {
			return &clients[i]
		}
	}
	if s.Started == nil || s.Ended == nil {
		return nil
	}
	var best *pairRow
	for i := range clients {
		if containsServer(clients[i], s) && closerThan(clients[i], best) {
			best = &clients[i]
		}
	}
	return best
}

// hostsByPair is the host of each pair id that a transport row carries; with several transports the lowest span id
// decides.
func hostsByPair(rows []pairRow, transports map[string]string) map[string]string {
	type entry struct{ transport, host string }
	byPair := map[string]entry{}
	for _, r := range rows {
		host, ok := transports[r.SpanID]
		if !ok || r.PairID == nil {
			continue
		}
		if known, seen := byPair[*r.PairID]; !seen || r.SpanID < known.transport {
			byPair[*r.PairID] = entry{r.SpanID, host}
		}
	}
	out := make(map[string]string, len(byPair))
	for pair, e := range byPair {
		out[pair] = e.host
	}
	return out
}

// twinClients is, for each client transport row, each row that shares the pair id of one, and each server row with no
// pair id, the span id of the client row whose call it is part of. One trace only.
func twinClients(rows []pairRow) map[string]string {
	var clients []pairRow
	for _, r := range rows {
		if r.Side == "client" && r.PairID == nil {
			clients = append(clients, r)
		}
	}
	transports := transportHosts(rows)
	out := make(map[string]string, len(transports))
	for k, v := range transports {
		out[k] = v
	}
	addPairedHosts(out, rows, hostsByPair(rows, transports))
	addUnpairedServers(out, rows, clients, transports)
	return out
}

// addPairedHosts gives each row that has a pair id the host of its pair, unless it has one already.
func addPairedHosts(out map[string]string, rows []pairRow, byPair map[string]string) {
	for _, r := range rows {
		if r.PairID == nil {
			continue
		}
		if found, ok := byPair[*r.PairID]; ok {
			if _, has := out[r.SpanID]; !has {
				out[r.SpanID] = found
			}
		}
	}
}

// addUnpairedServers gives each server row with no pair id the client row it is part of, or that row's transport host.
func addUnpairedServers(out map[string]string, rows, clients []pairRow, transports map[string]string) {
	for _, s := range rows {
		if s.Side != "server" || s.PairID != nil {
			continue
		}
		twin := twinOf(s, clients)
		if twin == nil {
			continue
		}
		if host, ok := transports[twin.SpanID]; ok {
			out[s.SpanID] = host
		} else {
			out[s.SpanID] = twin.SpanID
		}
	}
}

// callKeys is the logical call of each row, as a key: the rows of one call have one key. A row that folds into a client
// row has the key of that row; any other row with a pair id has `pair:<pair id>`; a row with neither is its own call,
// `<own prefix><span id>`. One trace only.
func callKeys(rows []pairRow, own string) map[string]string {
	twins := twinClients(rows)
	byID := make(map[string]pairRow, len(rows))
	for _, r := range rows {
		byID[r.SpanID] = r
	}
	keyOf := func(r pairRow) string {
		if r.PairID == nil {
			return own + r.SpanID
		}
		return "pair:" + *r.PairID
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		if host, ok := byID[twins[r.SpanID]]; ok {
			out[r.SpanID] = keyOf(host)
		} else {
			out[r.SpanID] = keyOf(r)
		}
	}
	return out
}

// groupCalls is the calls of a turn by logical key, in the order the keys first appear.
func groupCalls(calls []*DetailSpan) (keys []string, groups map[string][]*DetailSpan) {
	byKey := logicalKeys(calls)
	groups = map[string][]*DetailSpan{}
	for _, c := range calls {
		k, ok := byKey[c.SpanID]
		if !ok {
			k = c.SpanID
		}
		if _, seen := groups[k]; !seen {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], c)
	}
	return keys, groups
}

// Topics ------------------------------------------------------------------------------------------------------------

// ItemRow is a retrieved item as span_document holds it.
type ItemRow struct {
	CallSpanID  string
	Rank        int
	ItemRef     string
	Score       *float64
	Kind        string
	ContentHash *string
	TextHash    *string
	Declared    map[string]string
	Verifiable  bool
	Identified  bool
}

const declaredSourceID = "ctxflow.source_id"

// turnCalls is a turn with its tool call spans.
type turnCalls struct {
	v     TurnView
	calls []*DetailSpan
}

// topicsOfTurns is the topics of one conversation from its turns, their calls and the items of the retrieval calls.
func topicsOfTurns(perTurn []turnCalls, items map[string][]ItemRow) ConversationTopics {
	if len(perTurn) == 0 {
		return ConversationTopics{Documents: []string{}, Tools: []string{}}
	}
	docs := documentTopics(perTurn, items)
	tools := toolTopics(perTurn)
	documents := make([]string, 0, len(docs))
	for id := range docs {
		documents = append(documents, id)
	}
	sort.Slice(documents, func(i, j int) bool {
		a, b := docs[documents[i]], docs[documents[j]]
		if len(a.turns) != len(b.turns) {
			return len(a.turns) > len(b.turns)
		}
		if a.first != b.first {
			return a.first < b.first
		}
		return documents[i] < documents[j]
	})
	names := make([]string, 0, len(tools))
	for n := range tools {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if tools[names[i]] != tools[names[j]] {
			return tools[names[i]] > tools[names[j]]
		}
		return names[i] < names[j]
	})
	return ConversationTopics{
		Documents: head(documents, topicsShown), DocumentCount: len(documents),
		Tools: head(names, topicsShown), ToolCount: len(names),
	}
}

// docTopic is a document a conversation retrieved: the turns that retrieved it and the first of them.
type docTopic struct {
	turns map[string]bool
	first int
}

// documentTopics is the documents (declared source ids of retrieved chunks) of the turns, with the turns that retrieved each.
func documentTopics(perTurn []turnCalls, items map[string][]ItemRow) map[string]*docTopic {
	docs := map[string]*docTopic{}
	for order, p := range perTurn {
		for _, c := range p.calls {
			for _, row := range items[c.SpanID] {
				id := row.Declared[declaredSourceID]
				if id == "" || row.Kind != "chunk" {
					continue
				}
				d, ok := docs[id]
				if !ok {
					d = &docTopic{turns: map[string]bool{}, first: order}
					docs[id] = d
				}
				d.turns[p.v.Ref] = true
			}
		}
	}
	return docs
}

// toolTopics is how many logical calls each tool name had in the turns.
func toolTopics(perTurn []turnCalls) map[string]int {
	tools := map[string]int{}
	for _, p := range perTurn {
		keys, groups := groupCalls(p.calls)
		for _, k := range keys {
			// A logical call is a tool when one of its rows is a tool row; a bare retrieval or rerank span is a document
			// source only.
			var toolRows []*DetailSpan
			for _, r := range groups[k] {
				if isToolCallSpan(r) {
					toolRows = append(toolRows, r)
				}
			}
			if len(toolRows) > 0 {
				tools[callNameOf(namedRow(toolRows))]++
			}
		}
	}
	return tools
}

// namedRow is the row that names a call: the server side with a name first, else any row with a name, else the first.
func namedRow(rows []*DetailSpan) *DetailSpan {
	for _, r := range rows {
		if r.ToolName != nil && r.ToolSide != nil && *r.ToolSide == "server" {
			return r
		}
	}
	for _, r := range rows {
		if r.ToolName != nil {
			return r
		}
	}
	return rows[0]
}

func head(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Omissions ---------------------------------------------------------------------------------------------------------

// The omission kinds this version computes, in the order of the taxonomy.
var omissionKinds = []string{"no_retrieval", "tool_failed", "retrieval_failed", "stale_context"}

// Omission is what a turn shows it lacks.
type Omission struct {
	TurnRef         string
	ConversationRef *string
	AgentID         *string
	OccurredAt      string
	Kind            string
	Subject         string
	ReasonCode      string
	Reason          string
	Confidence      string
	Evidence        OmissionEvidence
}

// OmissionEvidence is what proves an omission: the spans of the calls, the items and the ledger events behind them.
type OmissionEvidence struct {
	ToolCallIDs     []string
	ContextItemRefs []string
	EvidenceIDs     []int64
}

type omissionCtx struct {
	v     TurnView
	base  Omission
	calls []*DetailSpan
}

func (c omissionCtx) seqOf(cs []*DetailSpan) []int64 {
	set := map[int64]bool{}
	if s := c.v.Trace.ByID[c.v.SpanID]; s != nil {
		set[s.Seq] = true
	}
	for _, x := range cs {
		set[x.Seq] = true
	}
	out := make([]int64, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func isClientCall(c *DetailSpan) bool { return callSide(c) == "client" }

func spanIDsOf(cs []*DetailSpan) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.SpanID
	}
	return out
}

// hasUnlinkedCall is true when a remote client call has no server call that pairs with it.
func hasUnlinkedCall(calls []*DetailSpan) bool {
	keys := logicalKeys(calls)
	for _, c := range calls {
		if !isClientCall(c) || c.ToolRemote == nil || !*c.ToolRemote {
			continue
		}
		linked := false
		for _, s := range calls {
			if s.ToolSide != nil && *s.ToolSide == "server" && s != c && keys[s.SpanID] == keys[c.SpanID] {
				linked = true
				break
			}
		}
		if !linked {
			return true
		}
	}
	return false
}

// noRetrievalOmissions is the `no_retrieval` omission of a turn: none when it has a retrieval, or the agent or turn
// cannot retrieve.
func noRetrievalOmissions(ctx omissionCtx, retrieves bool) []Omission {
	hasRetrieval, hasClient, action := false, false, false
	for _, c := range ctx.calls {
		hasRetrieval = hasRetrieval || callKindOf(c) == "retrieval"
		hasClient = hasClient || isClientCall(c)
		action = action || isToolCallSpan(c)
	}
	if hasRetrieval || hasUnlinkedCall(ctx.calls) {
		return nil
	}
	if ctx.v.Turn.Turn && !hasClient {
		return nil
	}
	if ctx.v.AgentID != nil && !retrieves {
		return nil
	}
	o := ctx.base
	o.Kind, o.Subject = "no_retrieval", ""
	o.ReasonCode, o.Reason, o.Confidence = "no_retrieval_call", "The turn has no retrieval call", "high"
	if action {
		o.ReasonCode, o.Reason, o.Confidence = "no_retrieval_tools_only", "The turn used tools but no retrieval", "low"
	}
	o.Evidence = OmissionEvidence{ToolCallIDs: spanIDsOf(ctx.calls), ContextItemRefs: []string{}, EvidenceIDs: ctx.seqOf(ctx.calls)}
	return []Omission{o}
}

// failedOmissions is the `tool_failed` and `retrieval_failed` omissions of a turn: one per logical call with a failed
// side.
func failedOmissions(ctx omissionCtx) []Omission {
	var out []Omission
	keys, groups := groupCalls(ctx.calls)
	for _, subject := range keys {
		rows := groups[subject]
		sides, tool := failingSides(rows)
		if len(sides) == 0 {
			continue
		}
		name := callNameOf(bestNamed(rows))
		suffix := " ended with status error (" + strings.Join(sides, " and ") + " side)"
		o := ctx.base
		o.Subject = subject
		o.Confidence = "high"
		o.Kind, o.ReasonCode, o.Reason = "retrieval_failed", "retrieval_error", "Retrieval "+name+suffix
		if tool {
			o.Kind, o.ReasonCode, o.Reason = "tool_failed", "tool_error", "Tool call "+name+suffix
		}
		o.Evidence = OmissionEvidence{ToolCallIDs: spanIDsOf(rows), ContextItemRefs: []string{}, EvidenceIDs: ctx.seqOf(rows)}
		out = append(out, o)
	}
	return out
}

// failingSides is the sides (sorted) of the rows of a call that failed, and whether any row is a tool call.
func failingSides(rows []*DetailSpan) (sides []string, tool bool) {
	set := map[string]bool{}
	for _, r := range rows {
		if callFailed(r) {
			set[callSide(r)] = true
		}
		tool = tool || isToolCallSpan(r)
	}
	for s := range set {
		sides = append(sides, s)
	}
	sort.Strings(sides)
	return sides, tool
}

// bestNamed is the row that names the call: a tool row first, the server side first.
func bestNamed(rows []*DetailSpan) *DetailSpan {
	rank := func(s *DetailSpan) int {
		n := 0
		if isToolCallSpan(s) {
			n += 2
		}
		if s.ToolSide != nil && *s.ToolSide == "server" {
			n++
		}
		return n
	}
	name := rows[0]
	for _, r := range rows[1:] {
		if rank(r) > rank(name) {
			name = r
		}
	}
	return name
}

// omissionsOfTurn is the omissions of one turn from its labelled trace (all kinds but stale context, low confidence
// included).
func omissionsOfTurn(v TurnView, retrieves bool) []Omission {
	calls := callsOfTurn(v.Trace, v.SpanID)
	occurred := time.Unix(0, 0)
	switch {
	case v.Turn.StartedAt != nil:
		occurred = *v.Turn.StartedAt
	case v.Turn.EndedAt != nil:
		occurred = *v.Turn.EndedAt
	default:
		if s := v.Trace.ByID[v.SpanID]; s != nil {
			occurred = s.ReceivedAt
		}
	}
	ctx := omissionCtx{
		v: v, calls: calls,
		base: Omission{TurnRef: v.Ref, ConversationRef: v.ConversationRef, AgentID: v.AgentID, OccurredAt: wire.ISO(occurred)},
	}
	return append(noRetrievalOmissions(ctx, retrieves), failedOmissions(ctx)...)
}

// countsByKind is the omissions per kind, high confidence only: low-confidence ones are listed but never counted.
func countsByKind(omissions []Omission) map[string]int {
	out := map[string]int{}
	for _, o := range omissions {
		if o.Confidence == "high" {
			out[o.Kind]++
		}
	}
	return out
}

// omissionCountsOf is the counts of one subject as the read API returns them: nil for a kind that is not available,
// never 0.
func omissionCountsOf(available map[string]bool, counts map[string]int) OmissionCounts {
	of := func(kind string) *int {
		if !available[kind] {
			return nil
		}
		n := counts[kind]
		return &n
	}
	return OmissionCounts{
		NoRetrieval: of("no_retrieval"), ToolFailed: of("tool_failed"), RetrievalFailed: of("retrieval_failed"), StaleContext: of("stale_context"),
	}
}
