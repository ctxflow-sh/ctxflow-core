package trace

import (
	"sort"
	"time"
)

// Per-trace labelling: which conversation, run, step and turn each span of one trace belongs to. Pure: no I/O and no
// clock. The reference is server/trace/label.ts, which holds the rules in full.

// LabelSpan holds the columns of the latest version of a span that the per-trace rules read.
type LabelSpan struct {
	TraceID         string
	SpanID          string
	ParentSpanID    *string
	StartedAt       *time.Time
	EndedAt         *time.Time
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
	LlmModel        *string
	LlmTokensIn     *int64
	LlmTokensOut    *int64
}

// Labeled is a label and the rule that decided it: Rule 0 own value, 1 one mark in the trace, 2 time containment, 3
// none. Value is nil only under rule 3. Inherited is true when the span sits in a step with no mark of its own and
// took the value from a mark outside the step that contains it in time (always with rule 2).
type Labeled struct {
	Value     *string
	Rule      int
	Inherited bool
}

// SpanLabel is the four labels of one span; Step and Turn hold span ids.
type SpanLabel struct {
	SpanID       string
	Conversation Labeled
	Run          Labeled
	Step         Labeled
	Turn         Labeled
}

// TraceTurn is one turn of a trace.
type TraceTurn struct {
	// TurnSpanID is the turn span: for a trace turn its earliest parentless span, for a step turn the step span.
	TurnSpanID string
	// TraceTurn is true when the trace has no agent turn span and is itself the turn.
	TraceTurn bool
	// StepTurn is true when the turn is a step with LLM or tool activity and no agent above or inside it.
	StepTurn     bool
	StartedAt    *time.Time
	EndedAt      *time.Time
	Status       string
	Conversation Labeled
	EndUser      *string
	// Agent is the agent id: agent_name, else agent_key.
	Agent             *string
	Step              Labeled
	TokensIn          *int64
	TokensOut         *int64
	Model             *string
	CountedLlmSpanIDs []string
}

// TraceLabels is the result of labelling one trace.
type TraceLabels struct {
	Spans map[string]SpanLabel
	Turns []TraceTurn
	// CountedLlmSpanIDs is every counted LLM span of the trace.
	CountedLlmSpanIDs []string
}

// MaxAgentHops is the most parent hops the sub-agent walk takes; the SQL readers walk the same number.
const MaxAgentHops = 32

type mark struct {
	id    string
	value string
	start *int64
	end   *int64
}

type node struct {
	id    string
	start *int64
	end   *int64
}

func isStep(s *LabelSpan) bool  { return s.StepName != nil }
func isAgent(s *LabelSpan) bool { return s.TurnKind != nil && *s.TurnKind == "agent" }
func isTool(s *LabelSpan) bool  { return s.ToolKind != nil }
func isLlm(s *LabelSpan) bool   { return s.LlmOperation != nil }
func reportsTokens(s *LabelSpan) bool {
	return s.LlmTokensIn != nil || s.LlmTokensOut != nil
}

func microsOf(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.UnixMicro()
	return &v
}

// containersOf are the marks that contain s in time (a mark never contains itself). Null times contain nothing.
func containersOf(s node, marks []mark) []mark {
	if s.start == nil || s.end == nil {
		return nil
	}
	var out []mark
	for _, m := range marks {
		if m.id == s.id || m.start == nil || m.end == nil {
			continue
		}
		if *m.start <= *s.start && *m.end >= *s.end {
			out = append(out, m)
		}
	}
	return out
}

// innermost is rule 2: the innermost of the containers of a span (the latest start, then the earliest end, then the
// lowest id). The containers must nest: the innermost has the smallest end of all of them. Two owner decisions
// relax that, and only that: a zero-length boundary (an earlier container ends exactly where the innermost starts),
// and every container holding the same value. Otherwise the containers overlap and the answer is none (rule 3).
func innermost(containers []mark) *mark {
	var best *mark
	minEnd := int64(1<<63 - 1)
	for i := range containers {
		m := &containers[i]
		if *m.end < minEnd {
			minEnd = *m.end
		}
		if best == nil || *m.start > *best.start ||
			(*m.start == *best.start && (*m.end < *best.end || (*m.end == *best.end && m.id < best.id))) {
			best = m
		}
	}
	if best == nil {
		return nil
	}
	if *best.end == minEnd {
		return best
	}
	nests := true
	for _, m := range containers {
		if *m.end < *best.end && *m.end != *best.start {
			nests = false
			break
		}
	}
	if nests {
		return best
	}
	same := true
	for _, m := range containers {
		if m.value != best.value {
			same = false
			break
		}
	}
	if same {
		return best
	}
	return nil
}

type markSet struct {
	marks  []mark
	byID   map[string]*mark
	single bool
}

func newMarkSet(marks []mark) markSet {
	set := markSet{marks: marks, byID: make(map[string]*mark, len(marks))}
	values := map[string]struct{}{}
	for i := range marks {
		set.byID[marks[i].id] = &marks[i]
		values[marks[i].value] = struct{}{}
	}
	set.single = len(values) == 1
	return set
}

type resolved struct {
	mark      *mark
	rule      int
	inherited bool
}

// resolve is rules 0-3 of one dimension for span s over its marks. Rule 0: s is a mark. Rule 1: all marks hold one
// distinct value. Rule 2: the innermost nesting container. Rule 3: none.
func resolve(s node, set markSet) resolved {
	if own, ok := set.byID[s.id]; ok {
		return resolved{mark: own, rule: 0}
	}
	if len(set.marks) == 0 {
		return resolved{rule: 3}
	}
	if set.single {
		return resolved{mark: &set.marks[0], rule: 1}
	}
	if m := innermost(containersOf(s, set.marks)); m != nil {
		return resolved{mark: m, rule: 2}
	}
	return resolved{rule: 3}
}

// inherit is the inheritance into a step: a step with no mark of a dimension of its own takes the mark from the outer
// marks that contain it in time (labelled rule 2 and inherited).
func inherit(step mark, outer markSet) *resolved {
	m := innermost(containersOf(node{step.id, step.start, step.end}, outer.marks))
	if m == nil {
		return nil
	}
	return &resolved{mark: m, rule: 2, inherited: true}
}

func labeled(r resolved) Labeled {
	l := Labeled{Rule: r.rule, Inherited: r.inherited}
	if r.mark != nil {
		v := r.mark.value
		l.Value = &v
	}
	return l
}

type labeler struct {
	spans   []*LabelSpan
	byID    map[string]*LabelSpan
	times   map[string]node
	ordered []*LabelSpan
}

// before is the order of every "first" in the rules: start (nulls last), then id.
func (l *labeler) before(a, b *LabelSpan) bool {
	x, y := l.times[a.SpanID].start, l.times[b.SpanID].start
	if (x == nil) != (y == nil) {
		return y == nil
	}
	if x != nil && *x != *y {
		return *x < *y
	}
	return a.SpanID < b.SpanID
}

func (l *labeler) node(s *LabelSpan) node { return l.times[s.SpanID] }

func (l *labeler) markOf(s *LabelSpan, value string) mark {
	n := l.times[s.SpanID]
	return mark{id: s.SpanID, value: value, start: n.start, end: n.end}
}

// turnMarks are the turn spans: an agent span that is not a sub-agent. An agent span is a sub-agent when, walking up
// its parent chain, an agent span or a tool span comes before any step span. A trace with no turn span but with
// activity is one turn on its earliest parentless span.
func (l *labeler) turnMarks() (marks []*LabelSpan, traceTurn bool) {
	isSubAgent := func(s *LabelSpan) bool {
		id := s.ParentSpanID
		for hop := 0; hop < MaxAgentHops && id != nil; hop++ {
			p, ok := l.byID[*id]
			if !ok {
				return false
			}
			if isAgent(p) || isTool(p) {
				return true
			}
			if isStep(p) {
				return false
			}
			id = p.ParentSpanID
		}
		return false
	}
	var agents []*LabelSpan
	for _, s := range l.spans {
		if isAgent(s) && !isSubAgent(s) {
			agents = append(agents, s)
		}
	}
	if len(agents) > 0 {
		return agents, false
	}
	active := false
	for _, s := range l.spans {
		if isAgent(s) || isLlm(s) || isTool(s) {
			active = true
			break
		}
	}
	if !active {
		return nil, false
	}
	sorted := append([]*LabelSpan(nil), l.spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return l.before(sorted[i], sorted[j]) })
	root := sorted[0]
	for _, s := range sorted {
		if s.ParentSpanID == nil {
			root = s
			break
		}
		if _, ok := l.byID[*s.ParentSpanID]; !ok {
			root = s
			break
		}
	}
	return []*LabelSpan{root}, true
}

// LabelTrace labels one trace (spans: the latest versions of its spans).
//
// Value dimensions (conversation, run, end user) use rules 0-3 over the carriers (spans with the column set). Span
// dimensions (step, turn) use the same rules over the marking spans. Steps split the trace: with more than one step
// span, the conversation and turn rules run inside each step (the spans in no step form one outside segment); the
// run rules run over the whole trace.
func LabelTrace(spans []LabelSpan) TraceLabels {
	l := &labeler{byID: map[string]*LabelSpan{}, times: map[string]node{}}
	for i := range spans {
		s := &spans[i]
		l.spans = append(l.spans, s)
		l.byID[s.SpanID] = s
		l.times[s.SpanID] = node{id: s.SpanID, start: microsOf(s.StartedAt), end: microsOf(s.EndedAt)}
	}
	l.ordered = append([]*LabelSpan(nil), l.spans...)
	sort.SliceStable(l.ordered, func(i, j int) bool { return l.before(l.ordered[i], l.ordered[j]) })

	var stepMarks []mark
	for _, s := range l.ordered {
		if isStep(s) {
			stepMarks = append(stepMarks, l.markOf(s, s.SpanID))
		}
	}
	stepSet := newMarkSet(stepMarks)
	step := make(map[string]resolved, len(spans))
	for _, s := range l.spans {
		step[s.SpanID] = resolve(l.node(s), stepSet)
	}

	var runMarks, userMarks, convAll []mark
	for _, s := range l.ordered {
		if s.PipelineRef != nil {
			runMarks = append(runMarks, l.markOf(s, *s.PipelineRef))
		}
		if s.EndUserRef != nil {
			userMarks = append(userMarks, l.markOf(s, *s.EndUserRef))
		}
		if s.ConversationKey != nil {
			convAll = append(convAll, l.markOf(s, *s.ConversationKey))
		}
	}
	runSet := newMarkSet(runMarks)
	run := make(map[string]resolved, len(spans))
	for _, s := range l.spans {
		run[s.SpanID] = resolve(l.node(s), runSet)
	}
	userSet := newMarkSet(userMarks)

	turnSpans, traceTurn := l.turnMarks()
	turnAll := make([]mark, 0, len(turnSpans))
	for _, s := range turnSpans {
		turnAll = append(turnAll, l.markOf(s, s.SpanID))
	}
	keys, segments := l.groupBySegment(stepMarks, step)
	conversation := map[string]resolved{}
	turn := map[string]resolved{}
	var stepTurns []*LabelSpan
	outer := map[string]bool{}
	for _, s := range segments[""] {
		outer[s.SpanID] = true
	}
	marks := segmentMarks{
		stepMarks: stepMarks, convAll: convAll, turnAll: turnAll, traceTurn: traceTurn,
		outerConv:  newMarkSet(filterMarks(convAll, outer)),
		outerTurns: newMarkSet(filterMarks(turnAll, outer)),
	}
	for _, key := range keys {
		if l.labelSegment(key, segments[key], marks, conversation, turn) {
			stepTurns = append(stepTurns, l.byID[key])
		}
	}

	// Counted LLM spans: LLM spans without a direct LLM child that reports tokens.
	parentsWithTokens := map[string]bool{}
	for _, s := range l.spans {
		if isLlm(s) && reportsTokens(s) && s.ParentSpanID != nil {
			parentsWithTokens[*s.ParentSpanID] = true
		}
	}
	var counted []*LabelSpan
	for _, s := range l.ordered {
		if isLlm(s) && !parentsWithTokens[s.SpanID] {
			counted = append(counted, s)
		}
	}

	labels := make(map[string]SpanLabel, len(spans))
	for _, s := range l.spans {
		labels[s.SpanID] = SpanLabel{
			SpanID:       s.SpanID,
			Conversation: labeled(conversation[s.SpanID]),
			Run:          labeled(run[s.SpanID]),
			Step:         labeled(step[s.SpanID]),
			Turn:         labeled(turn[s.SpanID]),
		}
	}
	turns := l.turnsOf(labels, counted, userSet, turnSpans, stepTurns, traceTurn)
	countedIDs := make([]string, len(counted))
	for i, s := range counted {
		countedIDs[i] = s.SpanID
	}
	return TraceLabels{Spans: labels, Turns: turns, CountedLlmSpanIDs: countedIDs}
}

func filterMarks(marks []mark, ids map[string]bool) []mark {
	var out []mark
	for _, m := range marks {
		if ids[m.id] {
			out = append(out, m)
		}
	}
	return out
}

// groupBySegment groups the spans of a trace by the step they sit in ("" for in no step), in order of first
// appearance; one group when the trace has at most one step.
func (l *labeler) groupBySegment(stepMarks []mark, step map[string]resolved) (keys []string, segments map[string][]*LabelSpan) {
	segments = map[string][]*LabelSpan{}
	for _, s := range l.ordered {
		key := ""
		if len(stepMarks) > 1 {
			if m := step[s.SpanID].mark; m != nil {
				key = m.id
			}
		}
		if _, ok := segments[key]; !ok {
			keys = append(keys, key)
		}
		segments[key] = append(segments[key], s)
	}
	return keys, segments
}

type segmentMarks struct {
	stepMarks  []mark
	convAll    []mark
	turnAll    []mark
	traceTurn  bool
	outerConv  markSet
	outerTurns markSet
}

// labelSegment sets the conversation and turn of the spans of one segment (rules 0-3 inside it; a step with no mark of
// a dimension inherits from the outer marks that contain it). It returns true when the step of the segment is a turn
// itself (a step with LLM or tool activity and no turn).
func (l *labeler) labelSegment(key string, members []*LabelSpan, marks segmentMarks, conversation, turn map[string]resolved) bool {
	ids := map[string]bool{}
	for _, s := range members {
		ids[s.SpanID] = true
	}
	convMarks := filterMarks(marks.convAll, ids)
	turnMarkList := marks.turnAll
	if !marks.traceTurn {
		turnMarkList = filterMarks(marks.turnAll, ids)
	}
	conv := newMarkSet(convMarks)
	turns := newMarkSet(turnMarkList)
	var stepMark *mark
	if key != "" {
		for i := range marks.stepMarks {
			if marks.stepMarks[i].id == key {
				stepMark = &marks.stepMarks[i]
				break
			}
		}
	}
	var convInherited, turnInherited *resolved
	if stepMark != nil && len(convMarks) == 0 {
		convInherited = inherit(*stepMark, marks.outerConv)
	}
	if stepMark != nil && !marks.traceTurn && len(turnMarkList) == 0 {
		turnInherited = inherit(*stepMark, marks.outerTurns)
	}
	asStepTurn := false
	if stepMark != nil && !marks.traceTurn && len(turnMarkList) == 0 && turnInherited == nil {
		for _, s := range members {
			if isLlm(s) || isTool(s) {
				asStepTurn = true
				break
			}
		}
	}
	for _, s := range members {
		if convInherited != nil {
			conversation[s.SpanID] = *convInherited
		} else {
			conversation[s.SpanID] = resolve(l.node(s), conv)
		}
		switch {
		case turnInherited != nil:
			turn[s.SpanID] = *turnInherited
		case asStepTurn && stepMark != nil:
			rule := 1
			if s.SpanID == key {
				rule = 0
			}
			turn[s.SpanID] = resolved{mark: stepMark, rule: rule}
		default:
			turn[s.SpanID] = resolve(l.node(s), turns)
		}
	}
	return asStepTurn
}

// extentOf is the first start and last end of a set of spans.
func (l *labeler) extentOf() (first, last *time.Time) {
	var starts, ends []*LabelSpan
	for _, s := range l.spans {
		n := l.times[s.SpanID]
		if n.start != nil {
			starts = append(starts, s)
		}
		if n.end != nil {
			ends = append(ends, s)
		}
	}
	sort.SliceStable(starts, func(i, j int) bool { return l.before(starts[i], starts[j]) })
	sort.SliceStable(ends, func(i, j int) bool { return *l.times[ends[i].SpanID].end > *l.times[ends[j].SpanID].end })
	if len(starts) > 0 {
		first = starts[0].StartedAt
	}
	if len(ends) > 0 {
		last = ends[0].EndedAt
	}
	return first, last
}

func sumOf(values []*int64) *int64 {
	var total int64
	present := false
	for _, v := range values {
		if v != nil {
			total += *v
			present = true
		}
	}
	if !present {
		return nil
	}
	return &total
}

// turnsOf are the turns of a trace, in the order of their spans.
func (l *labeler) turnsOf(labels map[string]SpanLabel, counted []*LabelSpan, userSet markSet, turnSpans, stepTurns []*LabelSpan, traceTurn bool) []TraceTurn {
	countedByTurn := map[string][]*LabelSpan{}
	for _, s := range counted {
		if v := labels[s.SpanID].Turn.Value; v != nil {
			countedByTurn[*v] = append(countedByTurn[*v], s)
		}
	}
	type entry struct {
		span     *LabelSpan
		stepTurn bool
	}
	var list []entry
	for _, t := range turnSpans {
		list = append(list, entry{t, false})
	}
	for _, t := range stepTurns {
		list = append(list, entry{t, true})
	}
	turns := make([]TraceTurn, 0, len(list))
	for _, e := range list {
		t := e.span
		mine := countedByTurn[t.SpanID]
		var reporting []*LabelSpan
		for _, s := range mine {
			if reportsTokens(s) {
				reporting = append(reporting, s)
			}
		}
		label := labels[t.SpanID]
		started, ended := t.StartedAt, t.EndedAt
		if traceTurn {
			started, ended = l.extentOf()
		}
		tokensIn, tokensOut := t.LlmTokensIn, t.LlmTokensOut
		if len(reporting) > 0 {
			ins := make([]*int64, len(reporting))
			outs := make([]*int64, len(reporting))
			for i, s := range reporting {
				ins[i], outs[i] = s.LlmTokensIn, s.LlmTokensOut
			}
			tokensIn, tokensOut = sumOf(ins), sumOf(outs)
		}
		var model *string
		ids := make([]string, len(mine))
		for i, s := range mine {
			ids[i] = s.SpanID
			if model == nil && s.LlmModel != nil {
				model = s.LlmModel
			}
		}
		var endUser *string
		if m := resolve(l.node(t), userSet).mark; m != nil {
			v := m.value
			endUser = &v
		}
		agent := t.AgentName
		if agent == nil {
			agent = t.AgentKey
		}
		turns = append(turns, TraceTurn{
			TurnSpanID: t.SpanID, TraceTurn: traceTurn, StepTurn: e.stepTurn, StartedAt: started, EndedAt: ended,
			Status: t.Status, Conversation: label.Conversation, EndUser: endUser, Agent: agent, Step: label.Step,
			TokensIn: tokensIn, TokensOut: tokensOut, Model: model, CountedLlmSpanIDs: ids,
		})
	}
	sort.SliceStable(turns, func(i, j int) bool { return l.before(l.byID[turns[i].TurnSpanID], l.byID[turns[j].TurnSpanID]) })
	return turns
}
