package analytics

import (
	"sort"
	"time"
)

// The per-trace labelling rules (port of server/trace/label.ts): which run, step, turn and conversation each span of
// one trace belongs to. Pure: no I/O, no clock. Only the parts the pipeline readers use are here (no token sums).

// maxAgentHops is the most parent hops the sub-agent walk takes.
const maxAgentHops = 32

// labelSpan is the columns of the latest version of a span that the per-trace rules read.
type labelSpan struct {
	SpanID          string
	ParentSpanID    *string
	StartedAt       *string // ISO 8601 with microseconds, UTC
	EndedAt         *string
	Status          string
	ConversationKey *string
	EndUserRef      *string
	PipelineRef     *string
	StepName        *string
	TurnKind        *string
	ToolKind        *string
	AgentName       *string
	AgentKey        *string
	LlmOperation    *string
}

// labelRule is the rule that decided a label: 0 own value, 1 one mark in the trace, 2 time containment, 3 none.
type labelRule int

// labeled is a label and the rule that decided it; Value is nil only under rule 3.
type labeled struct {
	Value     *string
	Rule      labelRule
	Inherited bool
}

// spanLabel is the four labels of one span.
type spanLabel struct {
	Conversation, Run, Step, Turn labeled
}

// traceTurn is one turn of a trace.
type traceTurn struct {
	TurnSpanID   string
	TraceTurn    bool
	StepTurn     bool
	StartedAt    *string
	EndedAt      *string
	Status       string
	Conversation labeled
	Agent        *string
	Step         labeled
}

// traceLabels is the labels of every span of a trace and its turns.
type traceLabels struct {
	Spans map[string]spanLabel
	Turns []traceTurn
}

type tm struct {
	v  int64
	ok bool
}

type mark struct {
	id, value  string
	start, end tm
}

func microsOf(text *string) tm {
	if text == nil {
		return tm{}
	}
	t, err := time.Parse(time.RFC3339Nano, *text)
	if err != nil {
		return tm{}
	}
	return tm{t.UnixMicro(), true}
}

func isStepSpan(s labelSpan) bool  { return s.StepName != nil }
func isAgentSpan(s labelSpan) bool { return s.TurnKind != nil && *s.TurnKind == "agent" }
func isToolSpan(s labelSpan) bool  { return s.ToolKind != nil }
func isLlmSpan(s labelSpan) bool   { return s.LlmOperation != nil }

// containersOf is the marks that contain s in time (a mark never contains itself). Null times contain nothing.
func containersOf(id string, start, end tm, marks []mark) []mark {
	if !start.ok || !end.ok {
		return nil
	}
	var out []mark
	for _, m := range marks {
		if m.id == id || !m.start.ok || !m.end.ok {
			continue
		}
		if m.start.v <= start.v && m.end.v >= end.v {
			out = append(out, m)
		}
	}
	return out
}

// tighter is true when m is a tighter container than best: later start, then earlier end, then lower id.
func tighter(m, best *mark) bool {
	if best == nil || m.start.v > best.start.v {
		return true
	}
	if m.start.v != best.start.v {
		return false
	}
	return m.end.v < best.end.v || (m.end.v == best.end.v && m.id < best.id)
}

// nestsOrSame is true when the containers nest around best, touch at one instant, or all hold best's value.
func nestsOrSame(containers []mark, best *mark) bool {
	nest, same := true, true
	for _, m := range containers {
		if m.end.v < best.end.v && m.end.v != best.start.v {
			nest = false
		}
		if m.value != best.value {
			same = false
		}
	}
	return nest || same
}

// innermost is rule 2: the innermost of the containers of a span (latest start, then earliest end, then lowest id),
// when they nest, touch at one instant or all hold the same value; nil otherwise.
func innermost(containers []mark) *mark {
	var best *mark
	minEnd := int64(1<<63 - 1)
	for i := range containers {
		m := &containers[i]
		minEnd = min(minEnd, m.end.v)
		if tighter(m, best) {
			best = m
		}
	}
	if best == nil {
		return nil
	}
	if best.end.v == minEnd || nestsOrSame(containers, best) {
		return best
	}
	return nil
}

type markSet struct {
	marks  []mark
	byID   map[string]mark
	single bool
}

func newMarkSet(marks []mark) markSet {
	byID := make(map[string]mark, len(marks))
	values := map[string]bool{}
	for _, m := range marks {
		byID[m.id] = m
		values[m.value] = true
	}
	return markSet{marks: marks, byID: byID, single: len(values) == 1}
}

type resolved struct {
	mark      *mark
	rule      labelRule
	inherited bool
}

// resolveMark is rules 0-3 of one dimension for the span (id, start, end) over its marks.
func resolveMark(id string, start, end tm, set markSet) resolved {
	if own, ok := set.byID[id]; ok {
		return resolved{mark: &own, rule: 0}
	}
	if len(set.marks) == 0 {
		return resolved{rule: 3}
	}
	if set.single {
		m := set.marks[0]
		return resolved{mark: &m, rule: 1}
	}
	if m := innermost(containersOf(id, start, end, set.marks)); m != nil {
		return resolved{mark: m, rule: 2}
	}
	return resolved{rule: 3}
}

// inheritMark is the inheritance into a step: a step with no mark of a dimension takes the outer mark that contains it.
func inheritMark(step mark, outer markSet) *resolved {
	if m := innermost(containersOf(step.id, step.start, step.end, outer.marks)); m != nil {
		return &resolved{mark: m, rule: 2, inherited: true}
	}
	return nil
}

func labeledOf(r resolved) labeled {
	l := labeled{Rule: r.rule, Inherited: r.inherited}
	if r.mark != nil {
		v := r.mark.value
		l.Value = &v
	}
	return l
}

type spanTimes map[string]struct{ start, end tm }

// byStartLess orders spans by start (nulls last), then id: the order of every "first" in the rules.
func byStartLess(times spanTimes) func(a, b labelSpan) bool {
	return func(a, b labelSpan) bool {
		x, y := times[a.SpanID].start, times[b.SpanID].start
		if x != y {
			if !x.ok {
				return false
			}
			if !y.ok {
				return true
			}
			return x.v < y.v
		}
		return a.SpanID < b.SpanID
	}
}

// isSubAgentSpan is true when an agent or tool span encloses s before any step does.
func isSubAgentSpan(s labelSpan, byID map[string]labelSpan) bool {
	id := s.ParentSpanID
	for hop := 0; hop < maxAgentHops && id != nil; hop++ {
		p, ok := byID[*id]
		if !ok {
			return false
		}
		if isAgentSpan(p) || isToolSpan(p) {
			return true
		}
		if isStepSpan(p) {
			return false
		}
		id = p.ParentSpanID
	}
	return false
}

func hasActivity(spans []labelSpan) bool {
	for _, s := range spans {
		if isAgentSpan(s) || isLlmSpan(s) || isToolSpan(s) {
			return true
		}
	}
	return false
}

// firstRoot is the first span (in order) with no parent in the trace; the first span when there is none.
func firstRoot(sorted []labelSpan, byID map[string]labelSpan) labelSpan {
	for _, s := range sorted {
		if s.ParentSpanID == nil {
			return s
		}
		if _, in := byID[*s.ParentSpanID]; !in {
			return s
		}
	}
	return sorted[0]
}

// turnMarks are the turn spans: an agent span that is not a sub-agent; with none, the earliest parentless span of a
// trace that has activity (the trace is then one turn).
func turnMarks(spans []labelSpan, byID map[string]labelSpan, less func(a, b labelSpan) bool) (marks []labelSpan, traceTurn bool) {
	var agents []labelSpan
	for _, s := range spans {
		if isAgentSpan(s) && !isSubAgentSpan(s, byID) {
			agents = append(agents, s)
		}
	}
	if len(agents) > 0 {
		return agents, false
	}
	if !hasActivity(spans) {
		return nil, false
	}
	sorted := append([]labelSpan(nil), spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return less(sorted[i], sorted[j]) })
	return []labelSpan{firstRoot(sorted, byID)}, true
}

// segmentMarks is the marks of the conversation and turn dimensions over a whole trace.
type segmentMarks struct {
	stepMarks, convAll, turnAll []mark
	traceTurn                   bool
	outerConv, outerTurns       markSet
}

type segment struct {
	key     *string
	members []labelSpan
	marks   segmentMarks
	node    func(s labelSpan) (string, tm, tm)
}

func turnResolved(s labelSpan, seg segment, stepMark *mark, inherited *resolved, turns markSet, asStepTurn bool) resolved {
	if inherited != nil {
		return *inherited
	}
	if asStepTurn && stepMark != nil {
		rule := labelRule(1)
		if seg.key != nil && s.SpanID == *seg.key {
			rule = 0
		}
		return resolved{mark: stepMark, rule: rule}
	}
	id, st, en := seg.node(s)
	return resolveMark(id, st, en, turns)
}

// marksOfMembers are the marks that belong to the spans in ids.
func marksOfMembers(all []mark, ids map[string]bool) []mark {
	var out []mark
	for _, m := range all {
		if ids[m.id] {
			out = append(out, m)
		}
	}
	return out
}

func stepMarkOf(seg segment) *mark {
	if seg.key == nil {
		return nil
	}
	for i := range seg.marks.stepMarks {
		if seg.marks.stepMarks[i].id == *seg.key {
			return &seg.marks.stepMarks[i]
		}
	}
	return nil
}

func hasLlmOrTool(members []labelSpan) bool {
	for _, s := range members {
		if isLlmSpan(s) || isToolSpan(s) {
			return true
		}
	}
	return false
}

// labelSegment sets the conversation and turn of the spans of one segment; true when its step is a turn itself.
func labelSegment(seg segment, conversation, turn map[string]resolved) bool {
	ids := make(map[string]bool, len(seg.members))
	for _, s := range seg.members {
		ids[s.SpanID] = true
	}
	convMarks := marksOfMembers(seg.marks.convAll, ids)
	turnMarkList := seg.marks.turnAll
	if !seg.marks.traceTurn {
		turnMarkList = marksOfMembers(seg.marks.turnAll, ids)
	}
	conv, turns := newMarkSet(convMarks), newMarkSet(turnMarkList)
	stepMark := stepMarkOf(seg)
	var convInherited, turnInherited *resolved
	if stepMark != nil && len(convMarks) == 0 {
		convInherited = inheritMark(*stepMark, seg.marks.outerConv)
	}
	noTurnMarks := stepMark != nil && !seg.marks.traceTurn && len(turnMarkList) == 0
	if noTurnMarks {
		turnInherited = inheritMark(*stepMark, seg.marks.outerTurns)
	}
	asStepTurn := noTurnMarks && turnInherited == nil && hasLlmOrTool(seg.members)
	for _, s := range seg.members {
		if convInherited != nil {
			conversation[s.SpanID] = *convInherited
		} else {
			id, st, en := seg.node(s)
			conversation[s.SpanID] = resolveMark(id, st, en, conv)
		}
		turn[s.SpanID] = turnResolved(s, seg, stepMark, turnInherited, turns, asStepTurn)
	}
	return asStepTurn
}

// extentOf is the first start and the last end of a set of spans.
func extentOf(members []labelSpan, times spanTimes, less func(a, b labelSpan) bool) (first, last *string) {
	var starts, ends []labelSpan
	for _, s := range members {
		if times[s.SpanID].start.ok {
			starts = append(starts, s)
		}
		if times[s.SpanID].end.ok {
			ends = append(ends, s)
		}
	}
	if len(starts) > 0 {
		sort.SliceStable(starts, func(i, j int) bool { return less(starts[i], starts[j]) })
		first = starts[0].StartedAt
	}
	if len(ends) > 0 {
		sort.SliceStable(ends, func(i, j int) bool { return times[ends[i].SpanID].end.v > times[ends[j].SpanID].end.v })
		last = ends[0].EndedAt
	}
	return first, last
}

// traceCtx is what the labelling of one trace shares.
type traceCtx struct {
	spans   []labelSpan
	byID    map[string]labelSpan
	times   spanTimes
	less    func(a, b labelSpan) bool
	ordered []labelSpan
}

func newTraceCtx(spans []labelSpan) traceCtx {
	c := traceCtx{spans: spans, byID: make(map[string]labelSpan, len(spans)), times: spanTimes{}}
	for _, s := range spans {
		c.byID[s.SpanID] = s
		c.times[s.SpanID] = struct{ start, end tm }{microsOf(s.StartedAt), microsOf(s.EndedAt)}
	}
	c.less = byStartLess(c.times)
	c.ordered = append([]labelSpan(nil), spans...)
	sort.SliceStable(c.ordered, func(i, j int) bool { return c.less(c.ordered[i], c.ordered[j]) })
	return c
}

func (c traceCtx) node(s labelSpan) (string, tm, tm) {
	return s.SpanID, c.times[s.SpanID].start, c.times[s.SpanID].end
}

func (c traceCtx) markOf(s labelSpan, value string) mark {
	_, st, en := c.node(s)
	return mark{id: s.SpanID, value: value, start: st, end: en}
}

// marksBy are the marks of the spans (in order) whose value is not nil.
func (c traceCtx) marksBy(value func(s labelSpan) *string) []mark {
	var out []mark
	for _, s := range c.ordered {
		if v := value(s); v != nil {
			out = append(out, c.markOf(s, *v))
		}
	}
	return out
}

// resolveAll resolves one dimension for every span.
func (c traceCtx) resolveAll(set markSet) map[string]resolved {
	out := make(map[string]resolved, len(c.spans))
	for _, s := range c.spans {
		id, st, en := c.node(s)
		out[s.SpanID] = resolveMark(id, st, en, set)
	}
	return out
}

// segmentation is the spans of a trace split by step: the keys in order (nil is the spans outside any step).
type segmentation struct {
	keys     []*string
	segments map[string][]labelSpan
	outside  []labelSpan
}

// splitByStep splits the trace: with more than one step span, each step is a segment.
func splitByStep(c traceCtx, multiStep bool, step map[string]resolved) segmentation {
	g := segmentation{segments: map[string][]labelSpan{}}
	haveOutside := false
	for _, s := range c.ordered {
		var key *string
		if m := step[s.SpanID].mark; multiStep && m != nil {
			id := m.id
			key = &id
		}
		if key == nil {
			if !haveOutside {
				g.keys = append(g.keys, nil)
				haveOutside = true
			}
			g.outside = append(g.outside, s)
			continue
		}
		if _, seen := g.segments[*key]; !seen {
			g.keys = append(g.keys, key)
		}
		g.segments[*key] = append(g.segments[*key], s)
	}
	return g
}

func (g segmentation) membersOf(key *string) []labelSpan {
	if key == nil {
		return g.outside
	}
	return g.segments[*key]
}

// labelSegments labels the conversation and turn of every segment; it returns the step spans that are turns.
func labelSegments(c traceCtx, g segmentation, marks segmentMarks) (conversation, turn map[string]resolved, stepTurns []labelSpan) {
	conversation, turn = map[string]resolved{}, map[string]resolved{}
	for _, key := range g.keys {
		seg := segment{key: key, members: g.membersOf(key), marks: marks, node: c.node}
		if labelSegment(seg, conversation, turn) {
			stepTurns = append(stepTurns, c.byID[*key])
		}
	}
	return conversation, turn, stepTurns
}

// buildTurn is the turn a span makes; a whole-trace turn spans the extent of the trace.
func buildTurn(c traceCtx, labels map[string]spanLabel, t labelSpan, wholeTrace, isStepTurn bool) traceTurn {
	first, last := t.StartedAt, t.EndedAt
	if wholeTrace {
		first, last = extentOf(c.spans, c.times, c.less)
	}
	agent := t.AgentName
	if agent == nil {
		agent = t.AgentKey
	}
	l := labels[t.SpanID]
	return traceTurn{TurnSpanID: t.SpanID, TraceTurn: wholeTrace, StepTurn: isStepTurn, StartedAt: first, EndedAt: last,
		Status: t.Status, Conversation: l.Conversation, Agent: agent, Step: l.Step}
}

func marksIn(all []mark, spans []labelSpan) []mark {
	ids := make(map[string]bool, len(spans))
	for _, s := range spans {
		ids[s.SpanID] = true
	}
	return marksOfMembers(all, ids)
}

// labelTrace labels one trace (spans: the latest versions of its spans).
func labelTrace(spans []labelSpan) traceLabels {
	c := newTraceCtx(spans)
	stepMarks := c.marksBy(func(s labelSpan) *string {
		if !isStepSpan(s) {
			return nil
		}
		id := s.SpanID
		return &id
	})
	runMarks := c.marksBy(func(s labelSpan) *string { return s.PipelineRef })
	step, run := c.resolveAll(newMarkSet(stepMarks)), c.resolveAll(newMarkSet(runMarks))

	turnSpans, wholeTrace := turnMarks(spans, c.byID, c.less)
	convAll := c.marksBy(func(s labelSpan) *string { return s.ConversationKey })
	var turnAll []mark
	for _, s := range turnSpans {
		turnAll = append(turnAll, c.markOf(s, s.SpanID))
	}
	g := splitByStep(c, len(stepMarks) > 1, step)
	marks := segmentMarks{stepMarks: stepMarks, convAll: convAll, turnAll: turnAll, traceTurn: wholeTrace,
		outerConv: newMarkSet(marksIn(convAll, g.outside)), outerTurns: newMarkSet(marksIn(turnAll, g.outside))}
	conversation, turn, stepTurns := labelSegments(c, g, marks)

	labels := make(map[string]spanLabel, len(spans))
	for _, s := range spans {
		labels[s.SpanID] = spanLabel{
			Conversation: labeledOf(conversation[s.SpanID]), Run: labeledOf(run[s.SpanID]),
			Step: labeledOf(step[s.SpanID]), Turn: labeledOf(turn[s.SpanID]),
		}
	}
	var turns []traceTurn
	for _, t := range turnSpans {
		turns = append(turns, buildTurn(c, labels, t, wholeTrace, false))
	}
	for _, t := range stepTurns {
		turns = append(turns, buildTurn(c, labels, t, wholeTrace, true))
	}
	sort.SliceStable(turns, func(i, j int) bool { return c.less(c.byID[turns[i].TurnSpanID], c.byID[turns[j].TurnSpanID]) })
	return traceLabels{Spans: labels, Turns: turns}
}
