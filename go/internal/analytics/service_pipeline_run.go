package analytics

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// runSteps are the steps of a run (at most maxRunSteps), their artifacts and the step each runs in.
type runSteps struct {
	run       *runRow
	steps     []stepRow
	truncated bool
	artifacts map[int64]*stepArtifacts
	traces    map[string]*labeledTrace
	parents   map[string]*string
}

// runsAround is true when step ran inside x. Siblings (the same parent span) may have run one after the other, so
// between two steps that share it step has to start in a later millisecond than x and in an earlier one than x ends,
// and x must not end before it. A step that ran after x never starts before x ends. Whole milliseconds, because some
// clients truncate the start to the millisecond but not the end, which makes consecutive steps overlap a little.
func runsAround(x, step stepRow) bool {
	if x.SpanID == step.SpanID || x.StartedText == nil || x.EndedText == nil {
		return false
	}
	if step.IsStep && x.ParentSpanID != nil && step.ParentSpanID != nil && *x.ParentSpanID == *step.ParentSpanID {
		return *x.StartedISO < *step.StartedISO && *step.StartedISO < *x.EndedISO && *x.EndedISO >= *step.EndedISO
	}
	return *x.StartedText <= *step.StartedText && *x.EndedText >= *step.EndedText
}

// enclosingStep is the innermost step that step ran inside: the latest start, then the earliest end.
func enclosingStep(step stepRow, same []stepRow) *stepRow {
	if step.StartedText == nil || step.EndedText == nil {
		return nil
	}
	var containers []stepRow
	for _, x := range same {
		if runsAround(x, step) {
			containers = append(containers, x)
		}
	}
	if len(containers) == 0 {
		return nil
	}
	innermost := slices.MinFunc(containers, func(a, b stepRow) int {
		return cmp.Or(cmp.Compare(*b.StartedText, *a.StartedText), cmp.Compare(*a.EndedText, *b.EndedText), cmp.Compare(a.SpanID, b.SpanID))
	})
	return &innermost
}

// stepParents are the span ids of the step each row runs in, by `trace/span` of the row.
func stepParents(rows, steps []stepRow, traces map[string]*labeledTrace) map[string]*string {
	inRun := map[string]bool{}
	byTrace := map[string][]stepRow{}
	for _, s := range steps {
		inRun[s.TraceID+"/"+s.SpanID] = true
		byTrace[s.TraceID] = append(byTrace[s.TraceID], s)
	}
	spansOf := map[string]map[string]parentSpan{}
	for _, t := range traces {
		m := make(map[string]parentSpan, len(t.Spans))
		for _, x := range t.Spans {
			m[x.SpanID] = parentSpan{ParentSpanID: x.ParentSpanID, IsStep: x.StepName != nil}
		}
		spansOf[t.TraceID] = m
	}
	out := map[string]*string{}
	for _, s := range rows {
		parent := stepAncestorOf(s.SpanID, spansOf[s.TraceID])
		if parent == nil {
			if e := enclosingStep(s, byTrace[s.TraceID]); e != nil {
				id := e.SpanID
				parent = &id
			}
		}
		if parent != nil && !inRun[s.TraceID+"/"+*parent] {
			parent = nil
		}
		out[s.TraceID+"/"+s.SpanID] = parent
	}
	return out
}

func labelStepTraces(ctx context.Context, tx db.TenantTx, env db.Environment, steps []stepRow) (map[string]*labeledTrace, error) {
	seen := map[string]bool{}
	var ids []string
	for _, s := range steps {
		if !seen[s.TraceID] && len(ids) < maxLabeledTraces {
			seen[s.TraceID] = true
			ids = append(ids, s.TraceID)
		}
	}
	return loadLabeledTraces(ctx, tx, env, ids)
}

func loadRunSteps(ctx context.Context, tx db.TenantTx, env db.Environment, run *runRow) (*runSteps, error) {
	steps := run.Steps
	if len(steps) > maxRunSteps {
		steps = steps[:maxRunSteps]
	}
	ids := make([]int64, len(steps))
	for i, s := range steps {
		ids[i] = s.ID
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, ids)
	if err != nil {
		return nil, err
	}
	traces, err := labelStepTraces(ctx, tx, env, steps)
	if err != nil {
		return nil, err
	}
	return &runSteps{
		run: run, steps: steps, truncated: len(run.Steps) > maxRunSteps, artifacts: artifacts, traces: traces,
		parents: stepParents(steps, steps, traces),
	}, nil
}

// stepTurns are the turns of the agents that ran inside each step, by `trace/span` of the step.
func stepTurns(traces map[string]*labeledTrace) map[string][]StepTurn {
	out := map[string][]StepTurn{}
	ids := make([]string, 0, len(traces))
	for id := range traces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		t := traces[id]
		turns := append([]trace.Turn(nil), t.Labels.Turns...)
		sort.SliceStable(turns, func(i, j int) bool {
			a, b := textOr(isoOf(turns[i].StartedAt), ""), textOr(isoOf(turns[j].StartedAt), "")
			if c := collation.Compare(a, b); c != 0 {
				return c < 0
			}
			return collation.Compare(turns[i].TurnSpanID, turns[j].TurnSpanID) < 0
		})
		for _, tu := range turns {
			if tu.Step.Value == nil {
				continue
			}
			key := t.TraceID + "/" + *tu.Step.Value
			out[key] = append(out[key], StepTurn{Ref: t.TraceID + "-" + tu.TurnSpanID, AgentName: tu.Agent})
		}
	}
	return out
}

// PipelineRun is the run with its children and steps; NOT_FOUND when the environment has no such run.
func (s *Service) PipelineRun(ctx context.Context, c tenant.Context, environmentID, runRef string) (out PipelineRunDetail, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		run, ok, err := readPipelineRun(ctx, tx, env, runRef)
		if err != nil {
			return err
		}
		if !ok {
			return noPipelineRun()
		}
		out = run
		return nil
	})
	return out, err
}

// readPipelineRun is the run with its children and steps over the snapshot of tx; false when there is no such run.
func readPipelineRun(ctx context.Context, tx db.TenantTx, env db.Environment, runRef string) (PipelineRunDetail, bool, error) {
	rows, err := readRunRows(ctx, tx, env, []string{runRef})
	if err != nil {
		return PipelineRunDetail{}, false, err
	}
	run := rows[runRef]
	if run == nil {
		return PipelineRunDetail{}, false, nil
	}
	childRefs, err := loadRunChildren(ctx, tx, env, []string{runRef}, []string{runRef}, maxRunChildren)
	if err != nil {
		return PipelineRunDetail{}, false, err
	}
	children, err := readRunRows(ctx, tx, env, childRefs)
	if err != nil {
		return PipelineRunDetail{}, false, err
	}
	loaded, err := loadRunSteps(ctx, tx, env, run)
	if err != nil {
		return PipelineRunDetail{}, false, err
	}
	calls, err := loadStepCalls(ctx, tx, env, loaded.steps, loaded.traces)
	if err != nil {
		return PipelineRunDetail{}, false, err
	}
	return runDetailOf(env, runRef, run, childRefs, children, loaded, calls), true, nil
}

func runDetailOf(env db.Environment, runRef string, run *runRow, childRefs []string, children map[string]*runRow, loaded *runSteps, calls map[string]stepCallSet) PipelineRunDetail {
	turns := stepTurns(loaded.traces)
	lineageStepOf := map[int64]lineageStep{}
	for _, l := range run.Lineage {
		lineageStepOf[l.RowID] = l
	}
	detail := PipelineRunDetail{
		PipelineRunSummary: run.summary(), RunErrors: []PipelineRunError{}, Children: []PipelineRunSummary{},
		Steps: make([]StepView, 0, len(loaded.steps)), StepsTruncated: loaded.truncated,
	}
	for _, ref := range childRefs {
		if c := children[ref]; c != nil {
			detail.Children = append(detail.Children, c.summary())
		}
	}
	for _, e := range run.RunErrors {
		detail.RunErrors = append(detail.RunErrors, PipelineRunError{Type: e.Type, Message: e.Message, Time: e.Time, Span: spanLinkOf(env.EnvironmentID, e.TraceID, e.SpanID, e.Seq)})
	}
	for _, st := range loaded.steps {
		lineage := lineageStepOf[st.ID]
		inputs, outputs, discarded := edgeFacts(lineage, loaded.artifacts[st.ID])
		missing := run.NotThroughBy[st.ID]
		shown := missing
		if len(shown) > maxStepNotThrough {
			shown = shown[:maxStepNotThrough]
		}
		nt := make([]NotThroughInput, len(shown))
		for i, n := range shown {
			nt[i] = NotThroughInput{Kind: n.Kind, Ref: n.Ref, VersionLabel: n.VersionLabel, VersionKey: n.VersionKey}
		}
		key := st.TraceID + "/" + st.SpanID
		var parentRef *string
		if p := loaded.parents[key]; p != nil {
			parentRef = p
		}
		stepTurnsOf := turns[key]
		if stepTurnsOf == nil {
			stepTurnsOf = []StepTurn{}
		}
		runRefCopy := runRef
		stepCalls := calls[key].orEmpty()
		detail.Steps = append(detail.Steps, StepView{
			Name: st.StepName, Status: lineage.status(), Superseded: run.Superseded[st.ID], Attempt: st.StepAttempt,
			StartedAt: textOr(st.StartedISO, ""), EndedAt: st.EndedISO, ServiceName: st.ServiceName, RunRef: &runRefCopy,
			TraceID: st.TraceID, SpanID: st.SpanID, Declared: declaredFacts(st), Span: spanLinkOf(env.EnvironmentID, st.TraceID, st.SpanID, st.Seq),
			ParentSpanRef: parentRef, Inputs: inputs, Outputs: outputs, Discarded: discarded, Turns: stepTurnsOf,
			Calls: stepCalls.calls, CallsTruncated: stepCalls.truncated, NotThrough: nt, NotThroughCount: len(missing),
		})
	}
	return detail
}

// dataWriters are the record writes of the run, oldest first: lineage spans, not steps.
func dataWriters(run *runRow) []stepRow {
	var out []stepRow
	for _, u := range run.Units {
		if !u.IsStep && u.StepKind != nil && *u.StepKind == "data-write" {
			out = append(out, u)
		}
	}
	sortByStart(out)
	return out
}

// graphStepOf is a step or a record write as the graph model reads it.
func graphStepOf(run *runRow, s stepRow, a *stepArtifacts, name string, parent *string, writer bool) graphStep {
	l := s.lineage()
	if a == nil {
		a = &stepArtifacts{}
	}
	g := graphStep{
		TraceID: s.TraceID, SpanID: s.SpanID, Seq: s.Seq, Name: name, ParentSpanID: parent, Writer: writer, Failed: l.Failed,
		Superseded: run.Superseded[s.ID], Depth: s.Depth, StartedText: s.StartedText, StartedISO: s.StartedISO, EndedText: s.EndedText,
		EndedISO: s.EndedISO, ServiceName: s.ServiceName,
	}
	for _, e := range stepEdges(l, *a) {
		switch {
		case e.Input != nil && e.Output == nil:
			g.Inputs = append(g.Inputs, *e.Input)
		case e.Output != nil && e.Input == nil:
			g.Outputs = append(g.Outputs, *e.Output)
		case e.Input != nil && e.Output != nil:
			g.Pairs = append(g.Pairs, mentionPair{*e.Input, *e.Output})
		}
	}
	return g
}

// graphSteps are the steps of the run and its record writes, each write named for the step it runs in.
func graphSteps(run *runRow, loaded *runSteps, writers []stepRow, writerArtifacts map[int64]*stepArtifacts) []graphStep {
	writerParents := stepParents(writers, loaded.steps, loaded.traces)
	nameOfStep := map[string]string{}
	var steps []graphStep
	for _, s := range loaded.steps {
		nameOfStep[s.TraceID+"/"+s.SpanID] = s.StepName
		steps = append(steps, graphStepOf(run, s, loaded.artifacts[s.ID], s.StepName, loaded.parents[s.TraceID+"/"+s.SpanID], false))
	}
	parentSpans := stepParentSpans(loaded.steps)
	for _, w := range writers {
		w.Depth = stepDepth(w, parentSpans)
		above := writerParents[w.TraceID+"/"+w.SpanID]
		if above == nil {
			continue
		}
		if name, ok := nameOfStep[w.TraceID+"/"+*above]; ok {
			steps = append(steps, graphStepOf(run, w, writerArtifacts[w.ID], name, above, true))
		}
	}
	return steps
}

// loadRunModel is the model of the run for the graph reads; nil when the environment has no such run.
func loadRunModel(ctx context.Context, tx db.TenantTx, env db.Environment, runRef string) (*runModel, bool, error) {
	rows, err := readRunRows(ctx, tx, env, []string{runRef})
	if err != nil {
		return nil, false, err
	}
	run := rows[runRef]
	if run == nil {
		return nil, false, nil
	}
	loaded, err := loadRunSteps(ctx, tx, env, run)
	if err != nil {
		return nil, false, err
	}
	allWriters := dataWriters(run)
	writers := allWriters[:min(len(allWriters), maxRunSteps)]
	ids := make([]int64, len(writers))
	for i, w := range writers {
		ids[i] = w.ID
	}
	writerArtifacts, err := loadStepArtifacts(ctx, tx, env, ids)
	if err != nil {
		return nil, false, err
	}
	return buildRunModel(graphSteps(run, loaded, writers, writerArtifacts)), loaded.truncated || len(allWriters) > maxRunSteps, nil
}

// readRunModel runs fn on the model of a run inside a read of the environment; NOT_FOUND when the run is not there.
func (s *Service) readRunModel(ctx context.Context, c tenant.Context, environmentID, runRef string, fn func(env db.Environment, model *runModel, truncated bool) error) error {
	return s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		model, truncated, err := loadRunModel(ctx, tx, env, runRef)
		if err != nil {
			return err
		}
		if model == nil {
			return noPipelineRun()
		}
		return fn(env, model, truncated)
	})
}

// PipelineRunGraph is the step graph of a run.
func (s *Service) PipelineRunGraph(ctx context.Context, c tenant.Context, environmentID, runRef string) (out PipelineRunGraph, err error) {
	err = s.readRunModel(ctx, c, environmentID, runRef, func(_ db.Environment, model *runModel, truncated bool) error {
		out = PipelineRunGraph{Nodes: model.Nodes, Edges: model.Edges, Truncated: truncated}
		return nil
	})
	return out, err
}

// RunItemsQuery is the filters of a page of items of a run.
type RunItemsQuery struct {
	Kind, Edge, Step string
	Cursor           string
	Limit            int
}

func decodeItemCursor(cursor string) (*[3]string, bool) {
	parts := decodeCursor(cursor)
	if len(parts) != 3 {
		return nil, false
	}
	var out [3]string
	for i, p := range parts {
		s, ok := p.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return &out, true
}

// PipelineRunItems is a page of the items of a run and its kinds.
func (s *Service) PipelineRunItems(ctx context.Context, c tenant.Context, environmentID, runRef string, q RunItemsQuery) (out RunItemsPage, err error) {
	err = s.readRunModel(ctx, c, environmentID, runRef, func(_ db.Environment, model *runModel, truncated bool) error {
		f := itemsFilter{Kind: optText(q.Kind), Edge: optText(q.Edge), Step: optText(q.Step), Limit: q.Limit}
		if q.Cursor != "" {
			after, ok := decodeItemCursor(q.Cursor)
			if !ok {
				return invalidCursor()
			}
			f.After = after
		}
		items, next := model.itemsPage(f)
		out = RunItemsPage{Items: items, Kinds: model.runKinds(), Truncated: truncated}
		if next != nil {
			b, err := json.Marshal(next)
			if err != nil {
				return err
			}
			cur := base64.RawURLEncoding.EncodeToString(b)
			out.NextCursor = &cur
		}
		return nil
	})
	return out, err
}

// PipelineRunItemPath is the path of one item inside a run; NOT_FOUND when the run or the item is not there.
func (s *Service) PipelineRunItemPath(ctx context.Context, c tenant.Context, environmentID, runRef, kind, ref string, version *string) (out RunItemPath, err error) {
	err = s.readRunModel(ctx, c, environmentID, runRef, func(env db.Environment, model *runModel, truncated bool) error {
		path := model.itemPath(pathStart{Kind: kind, Ref: ref, Version: version}, maxPathItems)
		if path == nil {
			return apierr.NewNotFound("Item not found")
		}
		execs := make([]RunPathExecutionView, len(path.Executions))
		for i, e := range path.Executions {
			execs[i] = RunPathExecutionView{Node: e.Node, TraceID: e.TraceID, SpanID: e.SpanID, Span: spanLinkOf(env.EnvironmentID, e.TraceID, e.SpanID, e.Seq)}
		}
		out = RunItemPath{Nodes: path.Nodes, Edges: path.Edges, Items: path.Items, Executions: execs, Ends: path.Ends, Truncated: path.Truncated || truncated}
		return nil
	})
	return out, err
}
