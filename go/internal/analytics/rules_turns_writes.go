package analytics

import (
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// Steps and record writes ---------------------------------------------------------------------------------------------

// maxInsideSteps is the most steps listed under one write: a write with a runaway tree stays readable.
const maxInsideSteps = 50

// traceStep is a step span of the turn's trace that places a record write: its ancestors and its children.
type traceStep struct {
	spanRef   string
	seq       int64 // ledger seq of the current version of the span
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
	return &traceStep{spanRef: s.SpanID, seq: s.Seq, parentRef: s.ParentSpanID, name: name, status: status, attempt: s.StepAttempt, startedAt: started.Truncate(time.Millisecond), endedAt: s.EndedAt}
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
	spanSeq     int64  // ledger seq of the current version of the write span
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
			observedAt: observed.Truncate(time.Millisecond), spanRef: r.SpanID, spanSeq: r.Seq, toolSpanRef: toolSpanRef,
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
		Span: trace.SpanLinkOf(place.envID, place.traceID, s.spanRef, s.seq), Name: s.name, Status: s.status, Attempt: s.attempt,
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
	link := trace.SpanLinkOf(place.envID, place.traceID, w.spanRef, w.spanSeq)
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
