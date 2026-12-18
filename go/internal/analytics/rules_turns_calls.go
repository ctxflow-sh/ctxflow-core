package analytics

import (
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The calls of one turn: the operations (HTTP, database, MCP) under each tool call, the records the tools wrote, the
// calls outside any tool, the MCP protocol calls and the transport of the model calls. An operation or a record belongs
// to the innermost call that contains it in time; the two sides of a call pair by the shared rule of call pairing. The
// reference is server/analytics/turn-operations.repo.ts and shared/{call-operations,operation-access}.ts.

// OperationView is one operation of a turn: an HTTP, database or MCP call, or the pair of an MCP call.
type OperationView struct {
	ID                int64           `json:"id"`
	Span              trace.SpanLink  `json:"span"`
	Protocol          string          `json:"protocol" enum:"http,db,mcp"`
	Sides             []string        `json:"sides" enum:"client,server"`
	Paired            bool            `json:"paired"`
	Method            *string         `json:"method" nullable:"true"`
	Scheme            *string         `json:"scheme" nullable:"true"`
	Host              *string         `json:"host" nullable:"true"`
	Port              *int32          `json:"port" nullable:"true"`
	Target            *string         `json:"target" nullable:"true"`
	TargetTemplate    *string         `json:"targetTemplate" nullable:"true"`
	TemplateDerived   bool            `json:"templateDerived"`
	System            *string         `json:"system" nullable:"true"`
	ServerName        *string         `json:"serverName" nullable:"true"`
	StatusCode        *int32          `json:"statusCode" nullable:"true"`
	Status            *string         `json:"status" nullable:"true" enum:"ok,error"`
	DeclaredOperation *string         `json:"declaredOperation" nullable:"true" enum:"read,write,update,delete"`
	Access            string          `json:"access" enum:"read,write,unknown"`
	AccessBasis       string          `json:"accessBasis" enum:"declared,graphql,method,none"`
	ProtocolCall      bool            `json:"protocolCall"`
	StartedAt         string          `json:"startedAt"`
	EndedAt           *string         `json:"endedAt" nullable:"true"`
	DurationMs        *int64          `json:"durationMs" nullable:"true"`
	Transport         []OperationView `json:"transport"`
}

// StepSummary is a step span as the turn shows it: name, outcome and time.
type StepSummary struct {
	Span       trace.SpanLink `json:"span"`
	Name       string         `json:"name"`
	Status     string         `json:"status" enum:"ok,failed"`
	Attempt    *int32         `json:"attempt" nullable:"true"`
	StartedAt  string         `json:"startedAt"`
	DurationMs *int64         `json:"durationMs" nullable:"true"`
}

// WriteStepView is a step in the chain of a record write: `around` runs above the write, `inside` under its span.
type WriteStepView struct {
	StepSummary
	Relation string `json:"relation" enum:"around,inside"`
	Depth    int    `json:"depth"`
}

// RecordWriteView is a record a `data.write` declared as written.
type RecordWriteView struct {
	SourceID   string
	Source     string
	ID         string
	Version    *string
	Writer     string
	ObservedAt string
	Span       *trace.SpanLink
	Write      *StepSummary
	Steps      []WriteStepView
}

// CallActivity is what a tool call, or "Outside a tool", did in the turn.
type CallActivity struct {
	Operations []OperationView
	Writes     []RecordWriteView
	Transport  []OperationView
}

// ProtocolCalls are the MCP protocol calls of the turn.
type ProtocolCalls struct {
	Count      int             `json:"count"`
	Methods    []string        `json:"methods"`
	Operations []OperationView `json:"operations"`
}

// ModelTransport is the HTTP transport of one model call, folded under it.
type ModelTransport struct {
	LlmCallRef string          `json:"llmCallRef"`
	LlmCall    trace.SpanLink  `json:"llmCall"`
	Operations []OperationView `json:"operations"`
}

// ToolCall is one tool span of a turn. A client and a server row of one call are two.
type ToolCall struct {
	ID                string
	SpanRef           string
	Span              trace.SpanLink
	ToolName          string
	Side              string
	Kind              *string
	Tool              bool
	Status            *string
	PairID            *string
	CallKey           string
	Remote            bool
	StartedAt         *string
	EndedAt           *string
	ServerName        *string
	Access            string
	DeclaredOperation *string
	DeclaredMismatch  bool
	Activity          CallActivity
}

// TurnCallsRead is the tool calls of a turn with their activity, and what ran outside them.
type TurnCallsRead struct {
	Calls          []ToolCall
	OutsideTool    CallActivity
	ProtocolCalls  ProtocolCalls
	ModelTransport []ModelTransport
}

// Access of an operation ----------------------------------------------------------------------------------------------

var (
	accessValues      = map[string]bool{"read": true, "write": true, "unknown": true}
	accessBasisValues = map[string]bool{"declared": true, "graphql": true, "method": true, "none": true}
	declaredValues    = map[string]bool{"read": true, "write": true, "update": true, "delete": true}
)

// parseDeclaredOperation is the declared operation when the value is one of read, write, update and delete.
func parseDeclaredOperation(v *string) *string {
	if v != nil && declaredValues[*v] {
		return v
	}
	return nil
}

func accessOfDeclared(declared string) string {
	if declared == "read" {
		return "read"
	}
	return "write"
}

// deriveToolAccess is the access of a tool from what its child calls did: `write` if any child writes; else `read` if
// all read; with no child, the declared one; else `unknown`. The declared operation is checked, not obeyed.
func deriveToolAccess(children []string, declared *string) string {
	for _, c := range children {
		if c == "write" {
			return "write"
		}
	}
	if len(children) == 0 {
		if declared == nil {
			return "unknown"
		}
		return accessOfDeclared(*declared)
	}
	for _, c := range children {
		if c != "read" {
			return "unknown"
		}
	}
	return "read"
}

// declaredMismatch is whether the tool declared one thing and what it did is something else. An `unknown` observation
// proves nothing.
func declaredMismatch(declared *string, observed string) bool {
	if declared == nil || observed == "unknown" {
		return false
	}
	return accessOfDeclared(*declared) != observed
}

// Operation rows ------------------------------------------------------------------------------------------------------

// operationRow is an operation (an HTTP, database or MCP call, made or served) of the span rows.
type operationRow struct {
	span      *DetailSpan
	envID     string
	protocol  string
	side      string
	operation *string
	status    *string
	access    string
	basis     string
	declared  *string
	startedAt time.Time
	endedAt   *time.Time
}

func (o operationRow) startMs() int64 { return o.startedAt.UnixMilli() }

// turnOperation is an operation of a turn with where it ran: under a tool call, or as the transport of a model or MCP
// call.
type turnOperation struct {
	operationRow
	toolSpanRef    string // empty: outside a tool
	modelTransport bool
	mcpTransport   bool
	llmCallRef     string
}

func valueOr(v *string, fallback string) string {
	if v != nil {
		return *v
	}
	return fallback
}

func orDefault(v *string, ok map[string]bool, fallback string) string {
	if v != nil && ok[*v] {
		return *v
	}
	return fallback
}

// operationRowOf is the operation a span makes or serves, or nil when the span is none.
func operationRowOf(envID string, s *DetailSpan) *operationRow {
	if s.AppProtocol == nil || (*s.AppProtocol != "http" && *s.AppProtocol != "db" && *s.AppProtocol != "mcp") {
		return nil
	}
	started := s.ReceivedAt
	if s.StartedAt != nil {
		started = *s.StartedAt
	}
	side := "client"
	if s.AppSide != nil && *s.AppSide == "server" {
		side = "server"
	}
	var status *string
	if s.AppStatus != nil && (*s.AppStatus == "ok" || *s.AppStatus == "error") {
		status = s.AppStatus
	}
	return &operationRow{
		span: s, envID: envID, protocol: *s.AppProtocol, side: side, operation: s.AppOperation, status: status,
		access: orDefault(s.AppAccess, accessValues, "unknown"), basis: orDefault(s.AppAccessBasis, accessBasisValues, "none"),
		declared: parseDeclaredOperation(s.AppDeclaredOp), startedAt: started.Truncate(time.Millisecond), endedAt: s.EndedAt,
	}
}

func durationOf(row operationRow) *int64 {
	if row.endedAt == nil {
		return nil
	}
	d := max(0, row.endedAt.UnixMilli()-row.startMs())
	return &d
}

// firstOf is the first non-nil value among the rows.
func firstOf[T any](rows []operationRow, pick func(*DetailSpan) *T) *T {
	for _, r := range rows {
		if v := pick(r.span); v != nil {
			return v
		}
	}
	return nil
}

// opNode is an operation view with the transport calls folded under it, filled after the view is placed.
type opNode struct {
	view      OperationView
	transport []*opNode
}

func (n *opNode) done() OperationView {
	v := n.view
	v.Transport = make([]OperationView, len(n.transport))
	for i, t := range n.transport {
		v.Transport[i] = t.done()
	}
	return v
}

func doneAll(nodes []*opNode) []OperationView {
	out := make([]OperationView, len(nodes))
	for i, n := range nodes {
		out[i] = n.done()
	}
	return out
}

// viewOf is one operation row as the API shows it; others are the rows of the same MCP pair.
func viewOf(row operationRow, others []operationRow) *opNode {
	all := append([]operationRow{row}, others...)
	var sides []string
	for _, s := range []string{"client", "server"} {
		for _, r := range all {
			if r.side == s {
				sides = append(sides, s)
				break
			}
		}
	}
	status := firstOf(all, func(s *DetailSpan) *string { return validStatus(s.AppStatus) })
	for _, r := range all {
		if r.status != nil && *r.status == "error" {
			e := "error"
			status = &e
			break
		}
	}
	s := row.span
	var endedAt *string
	if row.endedAt != nil {
		e := wire.ISO(*row.endedAt)
		endedAt = &e
	}
	return &opNode{view: OperationView{
		ID: s.ID, Span: trace.SpanLinkOf(row.envID, s.TraceID, s.SpanID), Protocol: row.protocol, Sides: sides, Paired: len(sides) > 1,
		Method: row.operation, Scheme: s.AppScheme, Host: s.AppHost, Port: s.AppPort,
		// The server span names the server and the resource when the client does not.
		Target:          firstOf(all, func(x *DetailSpan) *string { return x.AppTarget }),
		TargetTemplate:  firstOf(all, func(x *DetailSpan) *string { return x.AppTargetTemplate }),
		TemplateDerived: s.AppTemplateDerived != nil && *s.AppTemplateDerived, System: s.AppSystem,
		ServerName:        firstOf(all, func(x *DetailSpan) *string { return x.AppServer }),
		StatusCode:        firstOf(all, func(x *DetailSpan) *int32 { return x.AppStatusCode }),
		Status:            status,
		DeclaredOperation: row.declared, Access: row.access, AccessBasis: row.basis,
		ProtocolCall: s.AppProtocolCall != nil && *s.AppProtocolCall,
		StartedAt:    wire.ISO(row.startedAt), EndedAt: endedAt, DurationMs: durationOf(row),
	}}
}

func validStatus(s *string) *string {
	if s != nil && (*s == "ok" || *s == "error") {
		return s
	}
	return nil
}

// placedView is one operation view with the row that speaks for it and the spans it covers.
type placedView struct {
	node  *opNode
	row   *turnOperation
	spans []string
}

// operationViews is one view per operation, the two rows of an MCP pair as one: the client row speaks for the call and
// the server row adds what only it knows. A row with no pair id is a call seen from one side. Order: start of the
// speaking row.
func operationViews(rows []*turnOperation) []placedView {
	// A pair id is unique inside a trace only (a session id and a request id).
	keyOf := func(r *turnOperation) string { return r.span.TraceID + "|" + *r.span.PairID }
	byPair := map[string][]*turnOperation{}
	for _, r := range rows {
		if r.span.PairID != nil {
			byPair[keyOf(r)] = append(byPair[keyOf(r)], r)
		}
	}
	var out []placedView
	done := map[string]bool{}
	for _, r := range rows {
		if r.span.PairID == nil {
			out = append(out, placedView{node: viewOf(r.operationRow, nil), row: r, spans: []string{r.span.SpanID}})
			continue
		}
		if done[keyOf(r)] {
			continue
		}
		done[keyOf(r)] = true
		out = append(out, pairView(r, byPair[keyOf(r)]))
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].row, out[j].row
		if a.startMs() != b.startMs() {
			return a.startMs() < b.startMs()
		}
		return a.span.ID < b.span.ID
	})
	return out
}

// pairView is the view of the rows of one pair: the client row speaks for the call, the others add what only they know.
func pairView(first *turnOperation, group []*turnOperation) placedView {
	speaker := first
	for _, g := range group {
		if g.side == "client" {
			speaker = g
			break
		}
	}
	var others []operationRow
	spans := make([]string, len(group))
	for i, g := range group {
		spans[i] = g.span.SpanID
		if g != speaker {
			others = append(others, g.operationRow)
		}
	}
	return placedView{node: viewOf(speaker.operationRow, others), row: speaker, spans: spans}
}

// Steps and record writes ---------------------------------------------------------------------------------------------

// maxInsideSteps is the most steps listed under one write: a write with a runaway tree stays readable.
const maxInsideSteps = 50

// traceStep is a step span of the turn's trace that places a record write: its ancestors and its children.
type traceStep struct {
	spanRef   string
	parentRef *string
	name      string
	status    string
	attempt   *int32
	startedAt time.Time
	endedAt   *time.Time
}

func stepRowOf(s *DetailSpan) *traceStep {
	if s.StepKind == nil {
		return nil
	}
	name := *s.StepKind
	if s.StepName != nil {
		name = *s.StepName
	}
	status := "ok"
	if s.StepStatus != nil && *s.StepStatus == "failed" {
		status = "failed"
	}
	started := s.ReceivedAt
	if s.StartedAt != nil {
		started = *s.StartedAt
	}
	return &traceStep{spanRef: s.SpanID, parentRef: s.ParentSpanID, name: name, status: status, attempt: s.StepAttempt, startedAt: started.Truncate(time.Millisecond), endedAt: s.EndedAt}
}

type stepTree struct {
	byRef    map[string]*traceStep
	children map[string][]*traceStep
}

func newStepTree(steps []*traceStep) stepTree {
	t := stepTree{byRef: map[string]*traceStep{}, children: map[string][]*traceStep{}}
	for _, s := range steps {
		t.byRef[s.spanRef] = s
	}
	for _, s := range steps {
		if s.parentRef != nil {
			t.children[*s.parentRef] = append(t.children[*s.parentRef], s)
		}
	}
	return t
}

// recordWrite is a record a `data.write` of the turn's trace reported, with the span of the tool it ran in.
type recordWrite struct {
	sourceID    string
	dataSource  *string
	recordID    string
	version     *string
	writer      string
	observedAt  time.Time
	spanRef     string
	toolSpanRef string // empty: the write ran outside a tool
}

// artifactRef is a record an `output` artifact of a write span declared.
type artifactRef struct {
	spanRowID int64
	ref       string
	version   *string
}

// recordWritesOf is the records a `record_write` span wrote, one per `output` artifact of kind `record` it declared. A
// failed write is not a record written.
func recordWritesOf(r *DetailSpan, refs []artifactRef, toolSpanRef string) []recordWrite {
	if r.StepStatus != nil && *r.StepStatus == "failed" {
		return nil
	}
	prefix := ""
	if r.ObsDataSource != nil {
		prefix = *r.ObsDataSource + "/"
	}
	observed := r.ReceivedAt
	switch {
	case r.EndedAt != nil:
		observed = *r.EndedAt
	case r.StartedAt != nil:
		observed = *r.StartedAt
	}
	out := make([]recordWrite, len(refs))
	for i, a := range refs {
		id := a.ref
		if prefix != "" && strings.HasPrefix(a.ref, prefix) {
			id = strings.TrimPrefix(a.ref, prefix)
		}
		out[i] = recordWrite{
			sourceID: a.ref, dataSource: r.ObsDataSource, recordID: id, version: a.version, writer: valueOr(r.ServiceName, ""),
			observedAt: observed.Truncate(time.Millisecond), spanRef: r.SpanID, toolSpanRef: toolSpanRef,
		}
	}
	return out
}

// turnPlace is where the turn sits, for the steps around a write: its trace and the step it runs in.
type turnPlace struct {
	envID, traceID string
	// stepSpanRef is the step the turn runs in: steps at or above it are above the turn, not around its writes.
	stepSpanRef *string
}

// callStart is a tool call of the turn: its id and start.
type callStart struct {
	id, spanRef string
	startedAt   *time.Time
}

func stepSummaryOf(place turnPlace, s *traceStep) StepSummary {
	var dur *int64
	if s.endedAt != nil {
		d := max(0, s.endedAt.UnixMilli()-s.startedAt.UnixMilli())
		dur = &d
	}
	return StepSummary{
		Span: trace.SpanLinkOf(place.envID, place.traceID, s.spanRef), Name: s.name, Status: s.status, Attempt: s.attempt,
		StartedAt: wire.ISO(s.startedAt), DurationMs: dur,
	}
}

// stepsAround is the nearest steps above a write span, outermost first, up to the step the turn runs in (exclusive);
// with a tool, only those that started at or after the tool did.
func stepsAround(spanRef string, tool *callStart, place turnPlace, tree stepTree) []*traceStep {
	var around []*traceStep
	seen := map[string]bool{spanRef: true}
	var cursor *string
	if own := tree.byRef[spanRef]; own != nil {
		cursor = own.parentRef
	}
	for cursor != nil && (place.stepSpanRef == nil || *cursor != *place.stepSpanRef) && !seen[*cursor] {
		seen[*cursor] = true
		s := tree.byRef[*cursor]
		if s == nil || startsBefore(s, tool) {
			break
		}
		around = append([]*traceStep{s}, around...)
		cursor = s.parentRef
	}
	return around
}

// startsBefore is whether s is at or above the tool: it started before the tool did.
func startsBefore(s *traceStep, tool *callStart) bool {
	return tool != nil && tool.startedAt != nil && s.startedAt.UnixMilli() < tool.startedAt.UnixMilli()
}

type depthStep struct {
	step  *traceStep
	depth int
}

// stepsInside is every step under a span, depth first in start order, at most maxInsideSteps.
func stepsInside(spanRef string, tree stepTree) []depthStep {
	var out []depthStep
	seen := map[string]bool{spanRef: true}
	var walk func(ref string, depth int)
	walk = func(ref string, depth int) {
		for _, child := range tree.children[ref] {
			if len(out) >= maxInsideSteps || seen[child.spanRef] {
				return
			}
			seen[child.spanRef] = true
			out = append(out, depthStep{child, depth})
			walk(child.spanRef, depth+1)
		}
	}
	walk(spanRef, 0)
	return out
}

func writeView(w recordWrite, tool *callStart, place turnPlace, tree stepTree) RecordWriteView {
	link := trace.SpanLinkOf(place.envID, place.traceID, w.spanRef)
	view := RecordWriteView{
		SourceID: w.sourceID, Source: valueOr(w.dataSource, ""), ID: w.recordID, Version: w.version, Writer: w.writer,
		ObservedAt: wire.ISO(w.observedAt), Span: &link, Steps: []WriteStepView{},
	}
	if own := tree.byRef[w.spanRef]; own != nil {
		sum := stepSummaryOf(place, own)
		view.Write = &sum
	}
	for i, s := range stepsAround(w.spanRef, tool, place, tree) {
		view.Steps = append(view.Steps, WriteStepView{StepSummary: stepSummaryOf(place, s), Relation: "around", Depth: i})
	}
	for _, d := range stepsInside(w.spanRef, tree) {
		view.Steps = append(view.Steps, WriteStepView{StepSummary: stepSummaryOf(place, d.step), Relation: "inside", Depth: d.depth})
	}
	return view
}

// Assembling the turn --------------------------------------------------------------------------------------------------

type activityNodes struct {
	ops       []*opNode
	writes    []RecordWriteView
	transport []*opNode
}

func (a *activityNodes) done() CallActivity {
	return CallActivity{Operations: doneAll(a.ops), Writes: nonNilWrites(a.writes), Transport: doneAll(a.transport)}
}

func nonNilWrites(w []RecordWriteView) []RecordWriteView {
	if w == nil {
		return []RecordWriteView{}
	}
	return w
}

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
			LlmCallRef: g.ref, LlmCall: trace.SpanLinkOf(place.envID, place.traceID, g.ref), Operations: doneAll(g.ops),
		}
	}
	return out
}

// transportGroup is the transport operations of one model call.
type transportGroup struct {
	ref string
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
				g = &transportGroup{ref: pv.row.llmCallRef}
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

// transportCarrierOf is the carrier that holds the HTTP call http (its parent, when that is a carrier), if any: the
// rule is the parent link, not time.
func transportCarrierOf(http *DetailSpan, rows []*DetailSpan) *DetailSpan {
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
	rows := make([]pairRow, len(tools))
	for i, t := range tools {
		rows[i] = pairRow{
			SpanID: t.SpanID, ParentSpanID: t.ParentSpanID, Name: callNameOf(t), Side: callSide(t), PairID: t.PairID,
			Started: msOf(t.StartedAt), Ended: msOf(t.EndedAt),
		}
	}
	keys := callKeys(rows, "span:")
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
	var carriers []*DetailSpan
	for i := range in.trace.Spans {
		s := &in.trace.Spans[i]
		if isModelCallRow(s) || isMcpClientRow(s) {
			carriers = append(carriers, s)
		}
	}
	var out []*turnOperation
	for i := range in.trace.Spans {
		r := &in.trace.Spans[i]
		// The server row of a tool call is the call itself, not an operation of it.
		if !in.inTurn(r) || r.AppProtocol == nil || (r.ToolSide != nil && *r.ToolSide == "server") {
			continue
		}
		if op := in.operationOf(r, tools, carriers); op != nil {
			out = append(out, op)
		}
	}
	return out
}

// operationOf is the operation a span of the turn makes and where it ran; nil when the span is no operation.
func (in turnCallInput) operationOf(r *DetailSpan, tools, carriers []*DetailSpan) *turnOperation {
	base := operationRowOf(in.envID, r)
	if base == nil {
		return nil
	}
	op := &turnOperation{operationRow: *base}
	if t := innermost(r, tools); t != nil {
		op.toolSpanRef = t.SpanID
	}
	if base.protocol == "http" {
		if carrier := transportCarrierOf(r, carriers); carrier != nil {
			op.modelTransport = isModelCallRow(carrier)
			op.mcpTransport = !op.modelTransport
			op.llmCallRef = carrier.SpanID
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
	link := trace.SpanLinkOf(in.envID, in.trace.TraceID, t.SpanID)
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
		return 1<<62 - 1
	}
	return s.StartedAt.UnixMilli()
}
