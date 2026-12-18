package analytics

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// The omissions readers: the kinds and what they need, the summary and the page of the list, the keyset position, the
// stale-context omissions of a turn and the per-tool stats as pure functions of what the repo reads. The reference is
// server/analytics/omissions.repo.ts, shared/omissions.ts and the tool part of server/analytics/actions.repo.ts.

// staleContextComputed says whether the omissions readers compute `stale_context`. It needs the lineage engine
// (c6Aggregate, c6Availability, evaluateItems): until it lands the kind is unavailable with staleNotComputed, as in the
// turns code (kindsOf in service_turns.go). Only the readers of this file consult it.
const staleContextComputed = false

// c6CappedReason is why a count of `stale_context` is an undercount: the engine reads the newest items only.
const c6CappedReason = "Counted on the newest 20,000 retrieved items of the range"

// Omission list paging: a slice of the window is a day wide and doubles up to four days while it finds nothing, and one
// page makes at most maxScans candidate reads before it returns a short page with the cursor of where it stopped.
const (
	sliceStartSeconds = 86_400
	sliceMaxSeconds   = 4 * 86_400
	maxScans          = 6
	candidateBatch    = 100
)

// Tool stats caps: the tools listed per response, and the destinations listed per tool.
const (
	maxTools          = 200
	maxTargetsPerTool = 50
)

// omissionLabels is the label and the definition of each kind (OMISSION_CATALOG of shared/omissions.ts).
var omissionLabels = map[string]struct{ label, definition string }{
	"no_retrieval": {
		"Turn without retrieval",
		"An agent turn with no retrieval call, and no remote client call without a server twin (that call could have been the retrieval). " +
			"A turn that used tools but no retrieval is listed with low confidence (it may be an action that needs no documents) and is not counted.",
	},
	"tool_failed": {
		"Tool call failed",
		"A tool call (client or server side, a tool that returns retrieved items included) with status error. The client and the server call of one pair count once.",
	},
	"retrieval_failed": {
		"Retrieval failed",
		"A retrieval call (the generic retrieval span of a framework or SDK, or a rerank) with status error, client or server side. " +
			"The client and the server call of one pair count once. A tool that returns retrieved items (a native or MCP search tool) is a tool call: its failure is `tool_failed`.",
	},
	"stale_context": {
		"Retrieved context from a stale source",
		"A retrieved item whose source was deleted, or had another hash than the item, when it was retrieved (stale). One per turn and item. " +
			"The reason says which: `source_deleted`, `chunk_deleted` or `hash_mismatch`. Items whose source state is unknown or ambiguous are not counted. " +
			"Needs at least one item with a known state in the slice, else it is unavailable, never 0.",
	},
}

// staleReasonText is the sentence of each reason a stale item can have (LINEAGE_REASON_TEXT of shared/lineage.ts).
var staleReasonText = map[string]string{
	"source_deleted": "The source was deleted when the chunk was retrieved",
	"chunk_deleted":  "The chunk had been deleted from the index when it was retrieved",
	"hash_mismatch":  "The hash of the chunk differs from the source hash published at that time",
}

// OmissionKindSummary is the count of one kind in a slice.
type OmissionKindSummary struct {
	Kind          string
	Label         string
	Definition    string
	Status        string
	Count         *int
	Reason        *string
	UnlockedBy    *string
	PartialReason *string
}

// OmissionSummary is the count per kind of a slice: every kind is listed.
type OmissionSummary struct {
	EnvironmentID string
	From, To      string
	AgentID       *string
	Kinds         []OmissionKindSummary
}

// OmissionPage is a page of the omission list, newest first, and the kinds left out with their reason.
type OmissionPage struct {
	Items       []Omission
	NextCursor  *string
	Unavailable []UnavailableOmissionKind
}

// needsKnownC6 is whether a kind needs a known C6 state on some item of the slice, else a count of 0 would be a guess.
func needsKnownC6(kind string) bool { return kind == "stale_context" }

// kindReasons is why each kind is unavailable, nil when it is available. c6 is why C6 cannot be shown in the scope of
// the call, nil when some item has a known state or the scope was not checked (the kind is then judged by its signals).
func kindReasons(present map[Signal]bool, hasRetrieval bool, c6 *why) map[string]*why {
	out := make(map[string]*why, len(omissionKinds))
	for _, kind := range omissionKinds {
		spec := omissionSpecs[kind]
		w := unavailableWhy(spec.requires, spec.needsRetrieval, present, hasRetrieval)
		switch {
		case w != nil:
		case needsKnownC6(kind) && !staleContextComputed:
			w = &why{reason: staleNotComputed}
		case needsKnownC6(kind):
			w = c6
		}
		out[kind] = w
	}
	return out
}

// staleRequirementsMet is whether the signals that `stale_context` needs are present.
func staleRequirementsMet(present map[Signal]bool) bool {
	return len(missing(omissionSpecs["stale_context"].requires, present)) == 0
}

// availableKinds is the kinds with no reason against them, in the order of the taxonomy.
func availableKinds(reasons map[string]*why) []string {
	var out []string
	for _, kind := range omissionKinds {
		if reasons[kind] == nil {
			out = append(out, kind)
		}
	}
	return out
}

// splitKinds is the kinds the call asks for (all, or `only`) split into the available ones and the unavailable ones
// with their reason.
func splitKinds(reasons map[string]*why, only string) (available []string, unavailable []UnavailableOmissionKind) {
	unavailable = []UnavailableOmissionKind{}
	for _, kind := range omissionKinds {
		if only != "" && only != kind {
			continue
		}
		if w := reasons[kind]; w != nil {
			unavailable = append(unavailable, UnavailableOmissionKind{Kind: kind, Reason: w.reason, UnlockedBy: w.unlockedBy})
		} else {
			available = append(available, kind)
		}
	}
	return available, unavailable
}

// omissionSummaryOf is the summary: every kind, an unavailable one with its reason and no count. stale is the C6
// aggregate of the slice, nil when it was not computed.
func omissionSummaryOf(env, from, to string, agent *string, reasons map[string]*why, counts map[string]int, stale *C6Aggregate) OmissionSummary {
	out := OmissionSummary{EnvironmentID: env, From: from, To: to, AgentID: agent, Kinds: make([]OmissionKindSummary, len(omissionKinds))}
	for i, kind := range omissionKinds {
		spec := omissionLabels[kind]
		w := reasons[kind]
		k := OmissionKindSummary{Kind: kind, Label: spec.label, Definition: spec.definition, Status: "unavailable"}
		if w != nil {
			k.Reason, k.UnlockedBy = &w.reason, w.unlockedBy
		} else {
			n := counts[kind]
			k.Status, k.Count = "available", &n
			if kind == "stale_context" && stale != nil && stale.Coverage.Truncated {
				k.PartialReason = strp(c6CappedReason)
			}
		}
		out.Kinds[i] = k
	}
	return out
}

// c6UnavailableOf is why C6 cannot be shown (no item has a known state) and what unlocks it; nil when it can.
func c6UnavailableOf(c C6Coverage) *why {
	if c.Known > 0 {
		return nil
	}
	if c.Total == 0 {
		return &why{reason: "Nothing to count: no retrieved item in this slice"}
	}
	details := make([]string, 0, len(c.Unknown)+1)
	for _, u := range c.Unknown {
		details = append(details, fmt.Sprintf("%d %s", u.Count, u.ReasonCode))
	}
	if c.Ambiguous > 0 {
		details = append(details, fmt.Sprintf("%d ambiguous", c.Ambiguous))
	}
	out := &why{reason: fmt.Sprintf("No retrieved item has a known source state (0 of %d): %s", c.Total, strings.Join(details, ", "))}
	if len(c.Unknown) > 0 {
		out.unlockedBy = c.Unknown[0].UnlockedBy
	}
	return out
}

// omissionPosition is the keyset position of an omission: the turn (start time as text, trace, turn span), the kind and
// the md5 of the subject.
type omissionPosition struct {
	At      *string
	Trace   string
	Turn    string
	Kind    string
	Subject string
}

func encodeOmissionPosition(p omissionPosition) string {
	var at any
	if p.At != nil {
		at = *p.At
	}
	return encodeCursor(at, p.Trace, p.Turn, p.Kind, p.Subject)
}

// decodeOmissionPosition is the position a cursor holds; ok is false for anything else.
func decodeOmissionPosition(cursor string) (omissionPosition, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 5 {
		return omissionPosition{}, false
	}
	var out omissionPosition
	switch at := parts[0].(type) {
	case nil:
	case string:
		if !validCursorTime(at) {
			return omissionPosition{}, false
		}
		out.At = &at
	default:
		return omissionPosition{}, false
	}
	trace, ok1 := parts[1].(string)
	turn, ok2 := parts[2].(string)
	kind, ok3 := parts[3].(string)
	subject, ok4 := parts[4].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return omissionPosition{}, false
	}
	out.Trace, out.Turn, out.Kind, out.Subject = trace, turn, kind, subject
	return out, true
}

// afterInTurn is whether an omission of the cursor turn comes after the cursor: by kind, then by the md5 of its subject.
func afterInTurn(o Omission, hash string, p omissionPosition) bool {
	return o.Kind > p.Kind || (o.Kind == p.Kind && hash > p.Subject)
}

// beforeCursor is whether the omission of the turn at `key` comes at or before the cursor, so the page leaves it out.
func beforeCursor(after *omissionPosition, key omissionPosition, o Omission, hash string) bool {
	return after != nil && key.Trace == after.Trace && key.Turn == after.Turn && !afterInTurn(o, hash, *after)
}

// sortOmissionsInTurn orders the omissions of one turn: kind, then the md5 of the subject.
func sortOmissionsInTurn(rows []Omission, hashes map[string]string) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return hashes[rows[i].Subject] < hashes[rows[j].Subject]
	})
}

// omissionBaseOf is what the omissions of one turn share: the turn, its conversation and agent and its event time.
func omissionBaseOf(v TurnView) Omission {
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
	return Omission{TurnRef: v.Ref, ConversationRef: v.ConversationRef, AgentID: v.AgentID, OccurredAt: isoMillis(occurred)}
}

// sourceScore is how well an item declares its source: the id counts double the hash.
func sourceScore(r ItemRow) int {
	n := 0
	if r.Declared[declaredSourceID] != "" {
		n += 2
	}
	if r.Declared["ctxflow.source_hash"] != "" {
		n++
	}
	return n
}

// declaringCall is a call and the row of an item it returned.
type declaringCall struct {
	call *DetailSpan
	row  ItemRow
}

// bestCallPerItem is, for each item of a turn, the call that declares it best (the first one on a tie), in the order the
// items were first met.
func bestCallPerItem(calls []*DetailSpan, items map[string][]ItemRow) []declaringCall {
	var order []string
	best := map[string]declaringCall{}
	for _, call := range calls {
		for _, row := range items[call.SpanID] {
			have, ok := best[row.ItemRef]
			if !ok {
				order = append(order, row.ItemRef)
			}
			if !ok || sourceScore(row) > sourceScore(have.row) {
				best[row.ItemRef] = declaringCall{call: call, row: row}
			}
		}
	}
	out := make([]declaringCall, len(order))
	for i, ref := range order {
		out[i] = best[ref]
	}
	return out
}

// lineageItemOf is the item as the engine judges it: at the start of its call, or of the turn when the call has none.
func lineageItemOf(d declaringCall, turnStart *time.Time) LineageItem {
	callT := microsOf(d.call.StartedAt)
	t := callT
	if t == nil {
		t = microsOf(turnStart)
	}
	var origin *string
	switch {
	case callT != nil:
		origin = strp("tool_call")
	case t != nil:
		origin = strp("turn")
	}
	return LineageItem{Kind: d.row.Kind, ItemRef: d.row.ItemRef, Verifiable: d.row.Verifiable, Declared: d.row.Declared, T: t, TOrigin: origin}
}

// staleItem is a retrieved item judged stale in a turn.
type staleItem struct {
	ItemRef    string
	CallSpanID string
	ReasonCode string
	Seqs       []int64
}

// staleOmissionOf is the `stale_context` omission of one stale item of a turn.
func staleOmissionOf(v TurnView, s staleItem) Omission {
	o := omissionBaseOf(v)
	o.Kind, o.Subject, o.ReasonCode, o.Confidence = "stale_context", s.ItemRef, s.ReasonCode, "high"
	o.Reason = staleReasonText[s.ReasonCode]
	if o.Reason == "" {
		o.Reason = s.ReasonCode
	}
	seqs := append([]int64{}, s.Seqs...)
	if span := v.Trace.ByID[v.SpanID]; span != nil {
		seqs = append(seqs, span.Seq)
	}
	if call := v.Trace.ByID[s.CallSpanID]; call != nil {
		seqs = append(seqs, call.Seq)
	}
	o.Evidence = OmissionEvidence{ToolCallIDs: []string{s.CallSpanID}, ContextItemRefs: []string{s.ItemRef}, EvidenceIDs: sortedUnique(seqs)}
	return o
}

// sortedUnique is the numbers once each, ascending.
func sortedUnique(xs []int64) []int64 {
	set := make(map[int64]bool, len(xs))
	out := make([]int64, 0, len(xs))
	for _, x := range xs {
		if !set[x] {
			set[x] = true
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Tool stats -------------------------------------------------------------------------------------------------------

// ToolTarget is an endpoint or table a tool reached: one line per distinct destination.
type ToolTarget struct {
	Protocol        string
	Method          *string
	Host            *string
	System          *string
	Target          *string
	TemplateDerived bool
	Calls           int
	Access          string
}

// ToolDuration is the median and the 95th percentile of the duration of the calls, in milliseconds.
type ToolDuration struct {
	MedianMs, P95Ms *int64
}

// ToolStat is the calls of one tool in the window.
type ToolStat struct {
	ToolName    string
	Calls       int
	Failures    int
	Reads       int
	Writes      int
	Unknown     int
	Duration    ToolDuration
	Targets     []ToolTarget
	TargetCount int
}

// ToolStatsPage is the per-tool view of a window.
type ToolStatsPage struct {
	Window      AppliedWindow
	Items       []ToolStat
	ToolCount   int
	NextOffset  *int
	Unavailable *string
}

// toolRow is a tool as the statement returns it.
type toolRow struct {
	ToolName  string   `json:"tool_name"`
	Calls     int      `json:"calls"`
	Failures  int      `json:"failures"`
	Reads     int      `json:"reads"`
	Writes    int      `json:"writes"`
	Unknown   int      `json:"unknown"`
	MedianMs  *float64 `json:"median_ms"`
	P95Ms     *float64 `json:"p95_ms"`
	ToolCount int      `json:"tool_count"`
}

// targetRow is a destination of a tool as the statement returns it.
type targetRow struct {
	ToolName        string  `json:"tool_name"`
	Protocol        string  `json:"protocol"`
	Method          *string `json:"method"`
	Host            *string `json:"host"`
	System          *string `json:"system"`
	Target          *string `json:"target"`
	TemplateDerived bool    `json:"template_derived"`
	Calls           int     `json:"calls"`
	Access          string  `json:"access"`
	TargetCount     int     `json:"target_count"`
}

// roundMs is a duration in milliseconds as Math.round rounds it (halves up); nil stays nil.
func roundMs(v *float64) *int64 {
	if v == nil {
		return nil
	}
	n := int64(math.Floor(*v + 0.5))
	return &n
}

// toolStatsPageOf is the page of the tools and the first destinations of each, as the statement returned them.
func toolStatsPageOf(window AppliedWindow, offset int, tools []toolRow, targets []targetRow) ToolStatsPage {
	type found struct {
		list  []ToolTarget
		total int
	}
	byTool := map[string]*found{}
	for _, t := range targets {
		f := byTool[t.ToolName]
		if f == nil {
			f = &found{list: []ToolTarget{}, total: t.TargetCount}
			byTool[t.ToolName] = f
		}
		f.list = append(f.list, ToolTarget{
			Protocol: t.Protocol, Method: t.Method, Host: t.Host, System: t.System, Target: t.Target,
			TemplateDerived: t.TemplateDerived, Calls: t.Calls, Access: t.Access,
		})
	}
	out := ToolStatsPage{Window: window, Items: make([]ToolStat, len(tools))}
	if len(tools) > 0 {
		out.ToolCount = tools[0].ToolCount
	}
	if offset+len(tools) < out.ToolCount {
		next := offset + len(tools)
		out.NextOffset = &next
	}
	for i, t := range tools {
		item := ToolStat{
			ToolName: t.ToolName, Calls: t.Calls, Failures: t.Failures, Reads: t.Reads, Writes: t.Writes, Unknown: t.Unknown,
			Duration: ToolDuration{MedianMs: roundMs(t.MedianMs), P95Ms: roundMs(t.P95Ms)}, Targets: []ToolTarget{},
		}
		if f := byTool[t.ToolName]; f != nil {
			item.Targets, item.TargetCount = f.list, f.total
		}
		out.Items[i] = item
	}
	return out
}
