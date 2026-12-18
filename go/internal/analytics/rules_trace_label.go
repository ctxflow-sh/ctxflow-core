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

// innermost is rule 2: the innermost of the containers of a span (latest start, then earliest end, then lowest id),
// when they nest, touch at one instant or all hold the same value; nil otherwise.
func innermost(containers []mark) *mark {
	var best *mark
	minEnd := int64(1<<63 - 1)
	for i := range containers {
		m := &containers[i]
		if m.end.v < minEnd {
			minEnd = m.end.v
		}
		if best == nil || m.start.v > best.start.v ||
			(m.start.v == best.start.v && (m.end.v < best.end.v || (m.end.v == best.end.v && m.id < best.id))) {
			best = m
		}
	}
	if best == nil {
		return nil
	}
	if best.end.v == minEnd {
		return best
	}
	nest, same := true, true
	for _, m := range containers {
		if !(m.end.v >= best.end.v || m.end.v == best.start.v) {
			nest = false
		}
		if m.value != best.value {
			same = false
		}
	}
	if nest || same {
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

// turnMarks are the turn spans: an agent span that is not a sub-agent; with none, the earliest parentless span of a
// trace that has activity (the trace is then one turn).
func turnMarks(spans []labelSpan, byID map[string]labelSpan, less func(a, b labelSpan) bool) (marks []labelSpan, traceTurn bool) {
	isSubAgent := func(s labelSpan) bool {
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
	var agents []labelSpan
	for _, s := range spans {
		if isAgentSpan(s) && !isSubAgent(s) {
			agents = append(agents, s)
		}
	}
	if len(agents) > 0 {
		return agents, false
	}
	active := false
	for _, s := range spans {
		if isAgentSpan(s) || isLlmSpan(s) || isToolSpan(s) {
			active = true
		}
	}
	if !active {
		return nil, false
	}
	sorted := append([]labelSpan(nil), spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return less(sorted[i], sorted[j]) })
	root := sorted[0]
	for _, s := range sorted {
		if s.ParentSpanID == nil {
			root = s
			break
		}
		if _, in := byID[*s.ParentSpanID]; !in {
			root = s
			break
		}
	}
	return []labelSpan{root}, true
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

// labelSegment sets the conversation and turn of the spans of one segment; true when its step is a turn itself.
func labelSegment(seg segment, conversation, turn map[string]resolved) bool {
	ids := make(map[string]bool, len(seg.members))
	for _, s := range seg.members {
		ids[s.SpanID] = true
	}
	var convMarks, turnMarkList []mark
	for _, m := range seg.marks.convAll {
		if ids[m.id] {
			convMarks = append(convMarks, m)
		}
	}
	if seg.marks.traceTurn {
		turnMarkList = seg.marks.turnAll
	} else {
		for _, m := range seg.marks.turnAll {
			if ids[m.id] {
				turnMarkList = append(turnMarkList, m)
			}
		}
	}
	conv, turns := newMarkSet(convMarks), newMarkSet(turnMarkList)
	var stepMark *mark
	if seg.key != nil {
		for i := range seg.marks.stepMarks {
			if seg.marks.stepMarks[i].id == *seg.key {
				stepMark = &seg.marks.stepMarks[i]
				break
			}
		}
	}
	var convInherited, turnInherited *resolved
	if stepMark != nil && len(convMarks) == 0 {
		convInherited = inheritMark(*stepMark, seg.marks.outerConv)
	}
	if stepMark != nil && !seg.marks.traceTurn && len(turnMarkList) == 0 {
		turnInherited = inheritMark(*stepMark, seg.marks.outerTurns)
	}
	asStepTurn := false
	if stepMark != nil && !seg.marks.traceTurn && len(turnMarkList) == 0 && turnInherited == nil {
		for _, s := range seg.members {
			if isLlmSpan(s) || isToolSpan(s) {
				asStepTurn = true
				break
			}
		}
	}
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

// labelTrace labels one trace (spans: the latest versions of its spans).
func labelTrace(spans []labelSpan) traceLabels {
	byID := make(map[string]labelSpan, len(spans))
	times := spanTimes{}
	for _, s := range spans {
		byID[s.SpanID] = s
		times[s.SpanID] = struct{ start, end tm }{microsOf(s.StartedAt), microsOf(s.EndedAt)}
	}
	less := byStartLess(times)
	node := func(s labelSpan) (string, tm, tm) { return s.SpanID, times[s.SpanID].start, times[s.SpanID].end }
	ordered := append([]labelSpan(nil), spans...)
	sort.SliceStable(ordered, func(i, j int) bool { return less(ordered[i], ordered[j]) })
	markOf := func(s labelSpan, value string) mark {
		_, st, en := node(s)
		return mark{id: s.SpanID, value: value, start: st, end: en}
	}

	var stepMarks, runMarks []mark
	for _, s := range ordered {
		if isStepSpan(s) {
			stepMarks = append(stepMarks, markOf(s, s.SpanID))
		}
		if s.PipelineRef != nil {
			runMarks = append(runMarks, markOf(s, *s.PipelineRef))
		}
	}
	stepSet, runSet := newMarkSet(stepMarks), newMarkSet(runMarks)
	step := make(map[string]resolved, len(spans))
	run := make(map[string]resolved, len(spans))
	for _, s := range spans {
		id, st, en := node(s)
		step[s.SpanID] = resolveMark(id, st, en, stepSet)
		run[s.SpanID] = resolveMark(id, st, en, runSet)
	}

	turnSpans, wholeTrace := turnMarks(spans, byID, less)
	var convAll, turnAll []mark
	for _, s := range ordered {
		if s.ConversationKey != nil {
			convAll = append(convAll, markOf(s, *s.ConversationKey))
		}
	}
	for _, s := range turnSpans {
		turnAll = append(turnAll, markOf(s, s.SpanID))
	}

	// The steps split the trace: with more than one step span, each step is a segment.
	var keys []*string
	segments := map[string][]labelSpan{}
	var outside []labelSpan
	var haveOutside bool
	for _, s := range ordered {
		var key *string
		if len(stepMarks) > 1 {
			if m := step[s.SpanID].mark; m != nil {
				id := m.id
				key = &id
			}
		}
		if key == nil {
			if !haveOutside {
				keys = append(keys, nil)
				haveOutside = true
			}
			outside = append(outside, s)
			continue
		}
		if _, seen := segments[*key]; !seen {
			keys = append(keys, key)
		}
		segments[*key] = append(segments[*key], s)
	}
	outerIDs := map[string]bool{}
	for _, s := range outside {
		outerIDs[s.SpanID] = true
	}
	var outerConv, outerTurns []mark
	for _, m := range convAll {
		if outerIDs[m.id] {
			outerConv = append(outerConv, m)
		}
	}
	for _, m := range turnAll {
		if outerIDs[m.id] {
			outerTurns = append(outerTurns, m)
		}
	}
	marks := segmentMarks{stepMarks: stepMarks, convAll: convAll, turnAll: turnAll, traceTurn: wholeTrace,
		outerConv: newMarkSet(outerConv), outerTurns: newMarkSet(outerTurns)}
	conversation, turn := map[string]resolved{}, map[string]resolved{}
	var stepTurns []labelSpan
	for _, key := range keys {
		members := outside
		if key != nil {
			members = segments[*key]
		}
		if labelSegment(segment{key: key, members: members, marks: marks, node: node}, conversation, turn) {
			stepTurns = append(stepTurns, byID[*key])
		}
	}

	labels := make(map[string]spanLabel, len(spans))
	for _, s := range spans {
		labels[s.SpanID] = spanLabel{
			Conversation: labeledOf(conversation[s.SpanID]), Run: labeledOf(run[s.SpanID]),
			Step: labeledOf(step[s.SpanID]), Turn: labeledOf(turn[s.SpanID]),
		}
	}
	var turns []traceTurn
	build := func(t labelSpan, isStepTurn bool) traceTurn {
		first, last := t.StartedAt, t.EndedAt
		if wholeTrace {
			first, last = extentOf(spans, times, less)
		}
		agent := t.AgentName
		if agent == nil {
			agent = t.AgentKey
		}
		l := labels[t.SpanID]
		return traceTurn{TurnSpanID: t.SpanID, TraceTurn: wholeTrace, StepTurn: isStepTurn, StartedAt: first, EndedAt: last,
			Status: t.Status, Conversation: l.Conversation, Agent: agent, Step: l.Step}
	}
	for _, t := range turnSpans {
		turns = append(turns, build(t, false))
	}
	for _, t := range stepTurns {
		turns = append(turns, build(t, true))
	}
	sort.SliceStable(turns, func(i, j int) bool { return less(byID[turns[i].TurnSpanID], byID[turns[j].TurnSpanID]) })
	return traceLabels{Spans: labels, Turns: turns}
}
