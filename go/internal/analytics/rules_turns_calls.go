package analytics

import (
	"slices"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The calls of one turn: the operations (HTTP, database, MCP) under each tool call, the records the tools wrote, the
// calls outside any tool, the MCP protocol calls and the transport of the model calls. An operation or a record belongs
// to the innermost call that contains it in time; the two sides of a call pair by the shared rule of call pairing.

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
	StartedAt         string          `json:"startedAt" format:"date-time"`
	EndedAt           *string         `json:"endedAt" nullable:"true" format:"date-time"`
	DurationMs        *int64          `json:"durationMs" nullable:"true"`
	Transport         []OperationView `json:"transport"`
}

// StepSummary is a step span as the turn shows it: name, outcome and time.
type StepSummary struct {
	Span       trace.SpanLink `json:"span"`
	Name       string         `json:"name"`
	Status     string         `json:"status" enum:"ok,failed"`
	Attempt    *int32         `json:"attempt" nullable:"true"`
	StartedAt  string         `json:"startedAt" format:"date-time"`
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
	if slices.Contains(children, "write") {
		return "write"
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
	llmCallSeq     int64 // ledger seq of the model or MCP host call span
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
		ID: s.ID, Span: trace.SpanLinkOf(row.envID, s.TraceID, s.SpanID, s.Seq), Protocol: row.protocol, Sides: sides, Paired: len(sides) > 1,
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
