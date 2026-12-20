package analytics

import (
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// Assembling the turn --------------------------------------------------------------------------------------------------

// assembled is everything a turn did besides its tool calls' own rows.
type assembled struct {
	byTool         map[string]CallActivity
	outsideTool    CallActivity
	protocolCalls  ProtocolCalls
	modelTransport []ModelTransport
}

// assembleTurnCalls sorts the operations and writes of a turn into their places: the model transport under its model
// call, the protocol calls of every tool in one group, the rest under the tool call that ran them or "Outside a tool". A
// write whose tool is not in the turn goes outside: nothing is hidden.
func assembleTurnCalls(operations []*turnOperation, writes []recordWrite, calls []callStart, steps []*traceStep, place turnPlace) assembled {
	as := &assembler{
		toolBySpan: map[string]*callStart{}, known: map[string]bool{}, byTool: map[string]*activityNodes{}, outside: &activityNodes{},
		groupOf: map[string]*transportGroup{}, viewBySpan: map[string]*opNode{},
	}
	for i := range calls {
		as.toolBySpan[calls[i].spanRef] = &calls[i]
		as.known[calls[i].id] = true
	}
	as.placeOperations(operations)
	// The transport of an MCP call goes under it: under its operation, else under its tool call.
	for _, f := range as.mcpTransport {
		if host, ok := as.viewBySpan[f.ref]; ok {
			host.transport = append(host.transport, f.node)
			continue
		}
		a := as.activityOf(as.toolIDOf(f.ref))
		a.transport = append(a.transport, f.node)
	}
	tree := newStepTree(steps)
	for _, w := range writes {
		tool := as.toolBySpan[w.toolSpanRef]
		id := ""
		if tool != nil {
			id = tool.id
		}
		a := as.activityOf(id)
		a.writes = append(a.writes, writeView(w, tool, place, tree))
	}
	out := assembled{byTool: map[string]CallActivity{}, outsideTool: as.outside.done(), protocolCalls: protocolCallsOf(as.protocol)}
	for id, a := range as.byTool {
		out.byTool[id] = a.done()
	}
	out.modelTransport = make([]ModelTransport, len(as.groups))
	for i, g := range as.groups {
		out.modelTransport[i] = ModelTransport{
			LlmCallRef: g.ref, LlmCall: trace.SpanLinkOf(place.envID, place.traceID, g.ref, g.seq), Operations: doneAll(g.ops),
		}
	}
	return out
}

// transportGroup is the transport operations of one model call.
type transportGroup struct {
	ref string
	seq int64
	ops []*opNode
}

// mcpFold is an MCP transport operation and the span of the call it is the transport of.
type mcpFold struct {
	node *opNode
	ref  string
}

// assembler is the state of assembleTurnCalls: where each operation of a turn goes.
type assembler struct {
	toolBySpan   map[string]*callStart
	known        map[string]bool
	byTool       map[string]*activityNodes
	outside      *activityNodes
	groups       []*transportGroup
	groupOf      map[string]*transportGroup
	protocol     []*opNode
	viewBySpan   map[string]*opNode
	mcpTransport []mcpFold
}

// toolIDOf is the id of the tool call whose span is ref; empty when ref is no tool call of the turn.
func (as *assembler) toolIDOf(ref string) string {
	if c := as.toolBySpan[ref]; c != nil {
		return c.id
	}
	return ""
}

// activityOf is the activity of a tool call of the turn; any other id is "outside a tool".
func (as *assembler) activityOf(toolID string) *activityNodes {
	if toolID == "" || !as.known[toolID] {
		return as.outside
	}
	if a, ok := as.byTool[toolID]; ok {
		return a
	}
	a := &activityNodes{}
	as.byTool[toolID] = a
	return a
}

// placeOperations puts each operation view under its model call, in the protocol calls, in the MCP transport or under
// the tool call that ran it.
func (as *assembler) placeOperations(operations []*turnOperation) {
	for _, pv := range operationViews(operations) {
		for _, sp := range pv.spans {
			as.viewBySpan[sp] = pv.node
		}
		switch {
		case pv.row.modelTransport:
			g, ok := as.groupOf[pv.row.llmCallRef]
			if !ok {
				g = &transportGroup{ref: pv.row.llmCallRef, seq: pv.row.llmCallSeq}
				as.groupOf[pv.row.llmCallRef] = g
				as.groups = append(as.groups, g)
			}
			g.ops = append(g.ops, pv.node)
		case pv.row.mcpTransport:
			as.mcpTransport = append(as.mcpTransport, mcpFold{pv.node, pv.row.llmCallRef})
		case pv.node.view.ProtocolCall:
			as.protocol = append(as.protocol, pv.node)
		default:
			a := as.activityOf(as.toolIDOf(pv.row.toolSpanRef))
			a.ops = append(a.ops, pv.node)
		}
	}
}

func protocolCallsOf(protocol []*opNode) ProtocolCalls {
	out := ProtocolCalls{Count: len(protocol), Methods: []string{}, Operations: doneAll(protocol)}
	seen := map[string]bool{}
	for _, p := range protocol {
		if p.view.Method != nil && !seen[*p.view.Method] {
			seen[*p.view.Method] = true
			out.Methods = append(out.Methods, *p.view.Method)
		}
	}
	return out
}

// The tool calls of the turn ------------------------------------------------------------------------------------------

// isModelCallRow is whether the row is a model call: it has an LLM operation.
func isModelCallRow(s *DetailSpan) bool { return s.LlmOperation != nil }

// isMcpClientRow is whether the row is the client side of an MCP request.
func isMcpClientRow(s *DetailSpan) bool {
	return (s.ToolSide != nil && *s.ToolSide == "client" && s.ToolServer != nil) ||
		(s.AppProtocol != nil && *s.AppProtocol == "mcp" && s.AppSide != nil && *s.AppSide == "client")
}

// hostCallOf is the model or MCP client call that holds the HTTP call http (its parent), if any: the
// rule is the parent link, not time.
func hostCallOf(http *DetailSpan, rows []*DetailSpan) *DetailSpan {
	if http.ParentSpanID == nil {
		return nil
	}
	for _, r := range rows {
		if r.SpanID == *http.ParentSpanID && (isModelCallRow(r) || isMcpClientRow(r)) {
			return r
		}
	}
	return nil
}

func isToolRowSpan(s *DetailSpan) bool {
	return s.ToolKind != nil && isToolRowOf(*s.ToolKind, s.ToolName)
}

func msOf(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	m := t.UnixMilli()
	return &m
}

// contains is whether inner lies inside outer in time (both ends known).
func contains(outer, inner *DetailSpan) bool {
	os, oe, is, ie := msOf(outer.StartedAt), msOf(outer.EndedAt), msOf(inner.StartedAt), msOf(inner.EndedAt)
	return os != nil && oe != nil && is != nil && ie != nil && *os <= *is && *oe >= *ie
}

// innermost is the innermost of candidates that contains r in time (r itself excluded): the latest start wins.
func innermost(r *DetailSpan, candidates []*DetailSpan) *DetailSpan {
	var best *DetailSpan
	for _, c := range candidates {
		if c.SpanID == r.SpanID || !contains(c, r) {
			continue
		}
		if best == nil || valueMs(c.StartedAt) > valueMs(best.StartedAt) {
			best = c
		}
	}
	return best
}

func valueMs(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.UnixMilli()
}

// turnCallInput is what readTurnCalls reads of the trace of a turn: the spans of the turn and the artifacts of its
// record writes.
type turnCallInput struct {
	envID       string
	trace       *DetailTrace
	turnSpanID  string
	stepSpanRef *string
	artifacts   map[int64][]artifactRef
}

func (in turnCallInput) inTurn(s *DetailSpan) bool {
	l, ok := in.trace.Labels.Spans[s.SpanID]
	return ok && l.Turn.Value != nil && *l.Turn.Value == in.turnSpanID
}

// recordWriteSpans are the record_write spans of the turn.
func (in turnCallInput) recordWriteSpans() []*DetailSpan {
	var out []*DetailSpan
	for i := range in.trace.Spans {
		s := &in.trace.Spans[i]
		if s.ObsKind != nil && *s.ObsKind == "record_write" && in.inTurn(s) {
			out = append(out, s)
		}
	}
	return out
}

// callGroups gives each tool row its logical call: rows of one call share a group key.
func callGroups(tools, toolRows []*DetailSpan) map[string]string {
	keys := callKeys(pairRowsOf(tools, msOf), "span:")
	var groupOf func(t *DetailSpan) string
	groupOf = func(t *DetailSpan) string {
		own, ok := keys[t.SpanID]
		if !ok {
			own = "span:" + t.SpanID
		}
		if t.PairID != nil || isToolRowSpan(t) {
			return own
		}
		if host := hostToolRow(t, toolRows); host != nil {
			return groupOf(host)
		}
		return own
	}
	out := make(map[string]string, len(tools))
	for _, t := range tools {
		out[t.SpanID] = groupOf(t)
	}
	return out
}

// hostToolRow is the tool row a generic retrieval span is part of: its direct parent when that is a tool row, else the
// innermost tool row in time.
func hostToolRow(t *DetailSpan, toolRows []*DetailSpan) *DetailSpan {
	for _, c := range toolRows {
		if t.ParentSpanID != nil && c.SpanID == *t.ParentSpanID {
			return c
		}
	}
	return innermost(t, toolRows)
}

// turnOperations are the operations of the turn with where each ran.
func (in turnCallInput) turnOperations(tools []*DetailSpan) []*turnOperation {
	var hostCalls []*DetailSpan
	for i := range in.trace.Spans {
		s := &in.trace.Spans[i]
		if isModelCallRow(s) || isMcpClientRow(s) {
			hostCalls = append(hostCalls, s)
		}
	}
	var out []*turnOperation
	for i := range in.trace.Spans {
		r := &in.trace.Spans[i]
		// The server row of a tool call is the call itself, not an operation of it.
		if !in.inTurn(r) || r.AppProtocol == nil || (r.ToolSide != nil && *r.ToolSide == "server") {
			continue
		}
		if op := in.operationOf(r, tools, hostCalls); op != nil {
			out = append(out, op)
		}
	}
	return out
}

// operationOf is the operation a span of the turn makes and where it ran; nil when the span is no operation.
func (in turnCallInput) operationOf(r *DetailSpan, tools, hostCalls []*DetailSpan) *turnOperation {
	base := operationRowOf(in.envID, r)
	if base == nil {
		return nil
	}
	op := &turnOperation{operationRow: *base}
	if t := innermost(r, tools); t != nil {
		op.toolSpanRef = t.SpanID
	}
	if base.protocol == "http" {
		if host := hostCallOf(r, hostCalls); host != nil {
			op.modelTransport = isModelCallRow(host)
			op.mcpTransport = !op.modelTransport
			op.llmCallRef = host.SpanID
			op.llmCallSeq = host.Seq
		}
	}
	return op
}

// readTurnCalls is the tool calls of one turn and what ran in them, from the spans of its trace: a span is in the turn
// when the labels say so. The client and server rows of one call share their `access`. An operation runs in its nearest
// tool ancestor; an HTTP call that is a child of a model call is its transport.
func readTurnCalls(in turnCallInput) TurnCallsRead {
	tools, toolRows := in.toolSpans()
	groupByTool := callGroups(tools, toolRows)
	operations := in.turnOperations(tools)
	children, writes := in.observedAccess(tools, groupByTool, operations)
	ordered := orderedByStart(tools)
	starts := make([]callStart, len(ordered))
	for i, t := range ordered {
		starts[i] = callStart{id: t.SpanID, spanRef: t.SpanID, startedAt: t.StartedAt}
	}
	place := turnPlace{envID: in.envID, traceID: in.trace.TraceID, stepSpanRef: in.stepSpanRef}
	asm := assembleTurnCalls(operations, writes, starts, in.stepRows(), place)
	declared := declaredByGroup(tools, groupByTool)
	calls := make([]ToolCall, len(ordered))
	for i, t := range ordered {
		group := groupByTool[t.SpanID]
		access := deriveToolAccess(children[group], declared[group])
		activity, ok := asm.byTool[t.SpanID]
		if !ok {
			activity = CallActivity{Operations: []OperationView{}, Writes: []RecordWriteView{}, Transport: []OperationView{}}
		}
		calls[i] = in.toolCallOf(t, group, access, declared[group], activity)
	}
	return TurnCallsRead{Calls: calls, OutsideTool: asm.outsideTool, ProtocolCalls: asm.protocolCalls, ModelTransport: asm.modelTransport}
}

// toolSpans are the tool spans of the turn and, among them, the tool rows.
func (in turnCallInput) toolSpans() (tools, toolRows []*DetailSpan) {
	for i := range in.trace.Spans {
		s := &in.trace.Spans[i]
		if s.ToolKind != nil && in.inTurn(s) {
			tools = append(tools, s)
			if isToolRowSpan(s) {
				toolRows = append(toolRows, s)
			}
		}
	}
	return tools, toolRows
}

// observedAccess is what the child calls of each logical call did (its access, by group) and the records written, in
// time order.
func (in turnCallInput) observedAccess(tools []*DetailSpan, groupByTool map[string]string, operations []*turnOperation) (map[string][]string, []recordWrite) {
	children := map[string][]string{}
	addChild := func(toolSpanID, access string) {
		if group, ok := groupByTool[toolSpanID]; ok && toolSpanID != "" {
			children[group] = append(children[group], access)
		}
	}
	for _, o := range operations {
		if o.modelTransport || o.mcpTransport || (o.span.AppProtocolCall != nil && *o.span.AppProtocolCall) {
			continue
		}
		if o.span.PairID != nil && o.side == "server" {
			continue
		}
		addChild(o.toolSpanRef, o.access)
	}
	var writes []recordWrite
	for _, r := range in.recordWriteSpans() {
		toolSpanID := ""
		if t := innermost(r, tools); t != nil {
			toolSpanID = t.SpanID
		}
		addChild(toolSpanID, "write")
		writes = append(writes, recordWritesOf(r, in.artifacts[r.ID], toolSpanID)...)
	}
	sort.SliceStable(writes, func(i, j int) bool { return writes[i].observedAt.UnixMilli() < writes[j].observedAt.UnixMilli() })
	return children, writes
}

// stepRows are the step spans of the trace, in start order.
func (in turnCallInput) stepRows() []*traceStep {
	var steps []*traceStep
	for i := range in.trace.Spans {
		if s := stepRowOf(&in.trace.Spans[i]); s != nil {
			steps = append(steps, s)
		}
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].startedAt.UnixMilli() < steps[j].startedAt.UnixMilli() })
	return steps
}

// declaredByGroup is the operation each logical call declared: the first row that declares one.
func declaredByGroup(tools []*DetailSpan, groupByTool map[string]string) map[string]*string {
	out := map[string]*string{}
	for _, t := range tools {
		declared := parseDeclaredOperation(t.ToolDeclaredOp)
		if group, ok := groupByTool[t.SpanID]; ok && declared != nil && out[group] == nil {
			out[group] = declared
		}
	}
	return out
}

// orderedByStart is the spans by start time (those with none last), then by arrival.
func orderedByStart(spans []*DetailSpan) []*DetailSpan {
	ordered := append([]*DetailSpan(nil), spans...)
	sort.SliceStable(ordered, func(i, j int) bool {
		x, y := orderMs(ordered[i]), orderMs(ordered[j])
		if x != y {
			return x < y
		}
		return ordered[i].Seq < ordered[j].Seq
	})
	return ordered
}

func (in turnCallInput) toolCallOf(t *DetailSpan, group, access string, declared *string, activity CallActivity) ToolCall {
	link := trace.SpanLinkOf(in.envID, in.trace.TraceID, t.SpanID, t.Seq)
	return ToolCall{
		ID: t.SpanID, SpanRef: link.SpanRef, Span: link, ToolName: callNameOf(t),
		Side: valueOr(t.ToolSide, "client"), Kind: t.ToolKind, Tool: isToolRowSpan(t), Status: shownStatus(t.ToolStatus, t.EndedAt),
		PairID: t.PairID, CallKey: group, Remote: t.ToolRemote != nil && *t.ToolRemote, StartedAt: isoPtr(t.StartedAt), EndedAt: isoPtr(t.EndedAt),
		ServerName: t.ToolServer, Access: access, DeclaredOperation: parseDeclaredOperation(t.ToolDeclaredOp),
		DeclaredMismatch: declaredMismatch(declared, access), Activity: activity,
	}
}

func orderMs(s *DetailSpan) int64 {
	if s.StartedAt == nil {
		return noStartMilli
	}
	return s.StartedAt.UnixMilli()
}
