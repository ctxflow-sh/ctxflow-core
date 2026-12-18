package analytics

import (
	"sort"
	"strings"
)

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
	ctx := omissionCtx{v: v, calls: calls, base: omissionBaseOf(v)}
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
