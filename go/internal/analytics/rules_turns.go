package analytics

import (
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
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
	// What the cost of a call needs besides the columns of the labelling.
	LlmProvider         *string
	LlmTokensCacheRead  *int64
	LlmTokensCacheWrite *int64
	ID                  int64
	Seq                 int64
	ReceivedAt          time.Time
	Name                string
	ServiceName         *string
	ConversationTitle   *string
	ToolName            *string
	PipelineName        *string
	StepKind            *string
	StepAttempt         *int32
	StepStatus          *string
	ToolSide            *string
	ToolRemote          *bool
	ToolStatus          *string
	ToolServer          *string
	ToolDeclaredOp      *string
	PairID              *string
	// The prompt a model call used; see promptsOfTurn.
	PromptName    *string
	PromptVersion *int32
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
	// The columns of a selection step (a rerank or a select); nil on any other span.
	SelectionName     *string
	SelectionReason   *string
	SelectionReceived *int32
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

// agentRefOf is an agent as the read API names it: its declared id and its name, never a service.
func agentRefOf(id string, name *string) AgentRef {
	return AgentRef{ID: id, Name: name}
}

// turnSpanLink is the link of the turn span; its ledger seq is null when the span is not among the trace spans read.
func turnSpanLink(environmentID string, v TurnView) trace.SpanLink {
	link := trace.SpanLinkOf(environmentID, v.TraceID, v.SpanID, 0)
	link.LedgerSeq = nil
	if s := v.Trace.ByID[v.SpanID]; s != nil {
		link.LedgerSeq = &s.Seq
	}
	return link
}

// agentRefOfTurn is the agent of a turn from its turn span: its id and its name.
func agentRefOfTurn(v TurnView) *AgentRef {
	if v.AgentID == nil {
		return nil
	}
	var name *string
	if s := v.Trace.ByID[v.Turn.TurnSpanID]; s != nil {
		name = s.AgentName
	}
	ref := agentRefOf(*v.AgentID, name)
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

// shownCallName is the name a reader sees of a call: a retrieval that names no tool goes by the name of its span.
func shownCallName(s *DetailSpan) string {
	if s.ToolName == nil && callKindOf(s) == semconv.ToolKindRetrieval && s.Name != "" {
		return s.Name
	}
	return callNameOf(s)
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
	return callKeys(pairRowsOf(calls, microsOf), "call:")
}

// callsOfTurn is the tool call spans of a turn, in order: the tool spans the labels assign to the turn.
func callsOfTurn(t *DetailTrace, turnSpanID string) []*DetailSpan {
	return spansOfTurn(t, turnSpanID, isToolSpan)
}

// spansOfTurn are the spans of a turn that keep accepts, in call order. The spans of a trace are already the latest
// version of each.
func spansOfTurn(t *DetailTrace, turnSpanID string, keep func(*DetailSpan) bool) []*DetailSpan {
	var out []*DetailSpan
	for i := range t.Spans {
		s := &t.Spans[i]
		if !keep(s) {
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

const (
	declaredSourceID   = "ctxflow.source_id"
	declaredDataSource = "ctxflow.data.source"
)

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
