package trace

import (
	"math"
	"sort"
	"time"
)

// Per-trace labelling: which conversation, run, step and turn each span of one trace belongs to. Pure: no I/O and no
// clock.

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

// Turn is one turn of a trace.
type Turn struct {
	// TurnSpanID is the turn span: for a trace turn its earliest parentless span, for a step turn the step span.
	TurnSpanID string
	// Turn is true when the trace has no agent turn span and is itself the turn.
	Turn bool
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

// Labels is the result of labelling one trace.
type Labels struct {
	Spans map[string]SpanLabel
	Turns []Turn
	// CountedLlmSpanIDs is every counted LLM span of the trace.
	CountedLlmSpanIDs []string
}

// MaxAgentHops is the most parent hops the sub-agent walk and the wrapped-call walk take; the SQL readers walk the
// same number.
const MaxAgentHops = 32

type mark struct {
	id    string
	value string
	start *int64
	end   *int64
}

// spanTimes is the id and the time bounds of a span, in microseconds.
type spanTimes struct {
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
func containersOf(s spanTimes, marks []mark) []mark {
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
	best, minEnd := latestStart(containers)
	if best == nil {
		return nil
	}
	if *best.end == minEnd || nestsAround(containers, best) || allHold(containers, best.value) {
		return best
	}
	return nil
}

// latestStart is the container with the latest start (then the earliest end, then the lowest id) and the smallest end
// of all of them.
func latestStart(containers []mark) (*mark, int64) {
	var best *mark
	minEnd := int64(math.MaxInt64)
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
	return best, minEnd
}

// nestsAround is true when no container ends before best, except one that ends where best starts.
func nestsAround(containers []mark, best *mark) bool {
	for _, m := range containers {
		if *m.end < *best.end && *m.end != *best.start {
			return false
		}
	}
	return true
}

func allHold(containers []mark, value string) bool {
	for _, m := range containers {
		if m.value != value {
			return false
		}
	}
	return true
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

// resolve applies the label rules to one dimension for span s over its marks. Rule 0: s is a mark. Rule 1: all marks hold one
// distinct value. Rule 2: the innermost nesting container. Rule 3: none.
func resolve(s spanTimes, set markSet) resolved {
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
	m := innermost(containersOf(spanTimes{step.id, step.start, step.end}, outer.marks))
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
	times   map[string]spanTimes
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

func (l *labeler) timesOf(s *LabelSpan) spanTimes { return l.times[s.SpanID] }

func (l *labeler) markOf(s *LabelSpan, value string) mark {
	n := l.times[s.SpanID]
	return mark{id: s.SpanID, value: value, start: n.start, end: n.end}
}

// turnMarks are the turn spans: an agent span that is not a sub-agent. An agent span is a sub-agent when, walking up
// its parent chain, an agent span or a tool span comes before any step span. A trace with no turn span but with
// activity is one turn on its earliest parentless span.
func (l *labeler) turnMarks() (marks []*LabelSpan, traceTurn bool) {
	var agents []*LabelSpan
	for _, s := range l.spans {
		if isAgent(s) && !l.isSubAgent(s) {
			agents = append(agents, s)
		}
	}
	if len(agents) > 0 {
		return agents, false
	}
	if !l.hasActivity() {
		return nil, false
	}
	return []*LabelSpan{l.traceRoot()}, true
}

// isSubAgent is true when, walking up the parent chain of s, an agent span or a tool span comes before any step span.
func (l *labeler) isSubAgent(s *LabelSpan) bool {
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

func (l *labeler) hasActivity() bool {
	for _, s := range l.spans {
		if isAgent(s) || isLlm(s) || isTool(s) {
			return true
		}
	}
	return false
}

// traceRoot is the earliest span that has no parent in the trace (the earliest span when every span has one).
func (l *labeler) traceRoot() *LabelSpan {
	sorted := append([]*LabelSpan(nil), l.spans...)
	sort.SliceStable(sorted, func(i, j int) bool { return l.before(sorted[i], sorted[j]) })
	for _, s := range sorted {
		if s.ParentSpanID == nil {
			return s
		}
		if _, ok := l.byID[*s.ParentSpanID]; !ok {
			return s
		}
	}
	return sorted[0]
}

// LabelTrace labels one trace (spans: the latest versions of its spans).
//
// Value dimensions (conversation, run, end user) use the label rules over the spans that set the column. Span
// dimensions (step, turn) use the same rules over the marking spans. Steps split the trace: with more than one step
// span, the conversation and turn rules run inside each step (the spans in no step form one outside segment); the
// run rules run over the whole trace.
func LabelTrace(spans []LabelSpan) Labels {
	l := newLabeler(spans)
	stepMarks := l.stepMarks()
	step := l.resolveAll(newMarkSet(stepMarks))
	runMarks, userMarks, convAll := l.valueMarks()
	run := l.resolveAll(newMarkSet(runMarks))
	userSet := newMarkSet(userMarks)

	turnSpans, traceTurn := l.turnMarks()
	turnAll := make([]mark, 0, len(turnSpans))
	for _, s := range turnSpans {
		turnAll = append(turnAll, l.markOf(s, s.SpanID))
	}
	conversation, turn, stepTurns := l.labelSegments(stepMarks, step, convAll, turnAll, traceTurn)
	counted := l.countedLlm()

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
	return Labels{Spans: labels, Turns: turns, CountedLlmSpanIDs: countedIDs}
}

func newLabeler(spans []LabelSpan) *labeler {
	l := &labeler{byID: map[string]*LabelSpan{}, times: map[string]spanTimes{}}
	for i := range spans {
		s := &spans[i]
		l.spans = append(l.spans, s)
		l.byID[s.SpanID] = s
		l.times[s.SpanID] = spanTimes{id: s.SpanID, start: microsOf(s.StartedAt), end: microsOf(s.EndedAt)}
	}
	l.ordered = append([]*LabelSpan(nil), l.spans...)
	sort.SliceStable(l.ordered, func(i, j int) bool { return l.before(l.ordered[i], l.ordered[j]) })
	return l
}

// stepMarks are the marks of the step spans, in order.
func (l *labeler) stepMarks() []mark {
	var marks []mark
	for _, s := range l.ordered {
		if isStep(s) {
			marks = append(marks, l.markOf(s, s.SpanID))
		}
	}
	return marks
}

// resolveAll is the label rules for one dimension, for every span.
func (l *labeler) resolveAll(set markSet) map[string]resolved {
	out := make(map[string]resolved, len(l.spans))
	for _, s := range l.spans {
		out[s.SpanID] = resolve(l.timesOf(s), set)
	}
	return out
}

// valueMarks are the marks of the value dimensions: run, end user and conversation.
func (l *labeler) valueMarks() (run, user, conversation []mark) {
	for _, s := range l.ordered {
		if s.PipelineRef != nil {
			run = append(run, l.markOf(s, *s.PipelineRef))
		}
		if s.EndUserRef != nil {
			user = append(user, l.markOf(s, *s.EndUserRef))
		}
		if s.ConversationKey != nil {
			conversation = append(conversation, l.markOf(s, *s.ConversationKey))
		}
	}
	return run, user, conversation
}

// labelSegments labels conversation and turn segment by segment. stepTurns are the steps that are a turn themselves.
func (l *labeler) labelSegments(stepMarks []mark, step map[string]resolved, convAll, turnAll []mark, traceTurn bool) (conversation, turn map[string]resolved, stepTurns []*LabelSpan) {
	keys, segments := l.groupBySegment(stepMarks, step)
	conversation = map[string]resolved{}
	turn = map[string]resolved{}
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
	return conversation, turn, stepTurns
}

// countedLlm are the counted LLM spans: LLM spans with no LLM span below them that reports tokens, as a direct child or
// through plain spans only (see wraps).
func (l *labeler) countedLlm() []*LabelSpan {
	wrappers := map[string]bool{}
	for _, s := range l.spans {
		if isLlm(s) && reportsTokens(s) {
			if w := l.wrapperOf(s); w != nil && l.wraps(w, s) {
				wrappers[w.SpanID] = true
			}
		}
	}
	var counted []*LabelSpan
	for _, s := range l.ordered {
		if isLlm(s) && !wrappers[s.SpanID] {
			counted = append(counted, s)
		}
	}
	return counted
}

// isPlain is whether the span is not a model call, a tool (a retrieval included), an agent or a step.
func isPlain(s *LabelSpan) bool { return !isLlm(s) && !isTool(s) && !isAgent(s) && !isStep(s) }

// wraps is whether w, the first span above s that is not plain, wraps it: always as its direct parent; through plain
// spans only when w was open when s started (a missing end counts as open).
func (l *labeler) wraps(w, s *LabelSpan) bool {
	if *s.ParentSpanID == w.SpanID {
		return true
	}
	outer, at := l.timesOf(w), l.timesOf(s).start
	return at != nil && outer.start != nil && *outer.start <= *at && (outer.end == nil || *outer.end >= *at)
}

// wrapperOf is the first span above s that is not plain; nil when there is none within MaxAgentHops.
func (l *labeler) wrapperOf(s *LabelSpan) *LabelSpan {
	id := s.ParentSpanID
	for hop := 0; hop < MaxAgentHops && id != nil; hop++ {
		p, ok := l.byID[*id]
		if !ok || p == s {
			return nil
		}
		if !isPlain(p) {
			return p
		}
		id = p.ParentSpanID
	}
	return nil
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

// labelSegment sets the conversation and turn of the spans of one segment (the label rules inside it; a step with no mark of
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
	stepMark := stepMarkOf(key, marks.stepMarks)
	var convInherited, turnInherited *resolved
	if stepMark != nil && len(convMarks) == 0 {
		convInherited = inherit(*stepMark, marks.outerConv)
	}
	ownTurns := stepMark != nil && !marks.traceTurn && len(turnMarkList) == 0
	if ownTurns {
		turnInherited = inherit(*stepMark, marks.outerTurns)
	}
	asStepTurn := ownTurns && turnInherited == nil && anyActive(members)
	for _, s := range members {
		if convInherited != nil {
			conversation[s.SpanID] = *convInherited
		} else {
			conversation[s.SpanID] = resolve(l.timesOf(s), conv)
		}
		switch {
		case turnInherited != nil:
			turn[s.SpanID] = *turnInherited
		case asStepTurn:
			turn[s.SpanID] = stepTurnOf(s, key, stepMark)
		default:
			turn[s.SpanID] = resolve(l.timesOf(s), turns)
		}
	}
	return asStepTurn
}

// stepMarkOf is the mark of the step key; nil for the outside segment.
func stepMarkOf(key string, stepMarks []mark) *mark {
	if key == "" {
		return nil
	}
	for i := range stepMarks {
		if stepMarks[i].id == key {
			return &stepMarks[i]
		}
	}
	return nil
}

// anyActive is true when a span has LLM or tool activity.
func anyActive(spans []*LabelSpan) bool {
	for _, s := range spans {
		if isLlm(s) || isTool(s) {
			return true
		}
	}
	return false
}

// stepTurnOf is the turn of a span of a step that is a turn itself: rule 0 on the step span, rule 1 on the others.
func stepTurnOf(s *LabelSpan, key string, stepMark *mark) resolved {
	rule := 1
	if s.SpanID == key {
		rule = 0
	}
	return resolved{mark: stepMark, rule: rule}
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
func (l *labeler) turnsOf(labels map[string]SpanLabel, counted []*LabelSpan, userSet markSet, turnSpans, stepTurns []*LabelSpan, traceTurn bool) []Turn {
	countedByTurn := map[string][]*LabelSpan{}
	for _, s := range counted {
		if v := labels[s.SpanID].Turn.Value; v != nil {
			countedByTurn[*v] = append(countedByTurn[*v], s)
		}
	}
	turns := make([]Turn, 0, len(turnSpans)+len(stepTurns))
	for _, t := range turnSpans {
		turns = append(turns, l.turnOf(t, false, labels, countedByTurn[t.SpanID], userSet, traceTurn))
	}
	for _, t := range stepTurns {
		turns = append(turns, l.turnOf(t, true, labels, countedByTurn[t.SpanID], userSet, traceTurn))
	}
	sort.SliceStable(turns, func(i, j int) bool { return l.before(l.byID[turns[i].TurnSpanID], l.byID[turns[j].TurnSpanID]) })
	return turns
}

// turnOf is the turn of span t. mine are the counted LLM spans of the turn.
func (l *labeler) turnOf(t *LabelSpan, stepTurn bool, labels map[string]SpanLabel, mine []*LabelSpan, userSet markSet, traceTurn bool) Turn {
	label := labels[t.SpanID]
	started, ended := t.StartedAt, t.EndedAt
	if traceTurn {
		started, ended = l.extentOf()
	}
	tokensIn, tokensOut := tokensOfTurn(t, mine)
	var model *string
	ids := make([]string, len(mine))
	for i, s := range mine {
		ids[i] = s.SpanID
		if model == nil && s.LlmModel != nil {
			model = s.LlmModel
		}
	}
	var endUser *string
	if m := resolve(l.timesOf(t), userSet).mark; m != nil {
		v := m.value
		endUser = &v
	}
	agent := t.AgentName
	if agent == nil {
		agent = t.AgentKey
	}
	return Turn{
		TurnSpanID: t.SpanID, Turn: traceTurn, StepTurn: stepTurn, StartedAt: started, EndedAt: ended,
		Status: t.Status, Conversation: label.Conversation, EndUser: endUser, Agent: agent, Step: label.Step,
		TokensIn: tokensIn, TokensOut: tokensOut, Model: model, CountedLlmSpanIDs: ids,
	}
}

// tokensOfTurn are the tokens of a turn: the sum of its counted LLM spans that report tokens, else its own.
func tokensOfTurn(t *LabelSpan, mine []*LabelSpan) (in, out *int64) {
	var ins, outs []*int64
	for _, s := range mine {
		if reportsTokens(s) {
			ins = append(ins, s.LlmTokensIn)
			outs = append(outs, s.LlmTokensOut)
		}
	}
	if len(ins) == 0 {
		return t.LlmTokensIn, t.LlmTokensOut
	}
	return sumOf(ins), sumOf(outs)
}
