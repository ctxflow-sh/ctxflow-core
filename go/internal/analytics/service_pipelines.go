package analytics

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// PipelinesQuery is the query of the list of runs: a window by the start of the run, filters, a group and a page.
type PipelinesQuery struct {
	Range
	Status, Q, Name, Worker, Step string
	ArtifactKind, ArtifactRef     string
	GroupBy, Group, TZ            string
	Cursor                        string
	Limit                         int
}

func noPipelineRun() error { return apierr.NewNotFound("Run not found") }

func invalidGroup() error {
	return apierr.Of(apierr.Validation, "Invalid group", apierr.ValidationData{Issues: []apierr.ValidationIssue{}})
}

func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// readSteps reads the run spans of the runs, with the lineage spans of their traces that carry no run mark.
func readRunFacts(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string]*runFacts, error) {
	facts := map[string]*runFacts{}
	for i := 0; i < len(refs); i += runsPerRead {
		chunk := refs[i:min(i+runsPerRead, len(refs))]
		rows, err := loadStepRowsOfRuns(ctx, tx, env, chunk)
		if err != nil {
			return nil, err
		}
		chunkFacts := factsOf(rows)
		unmarked, err := unmarkedUnitsOf(ctx, tx, env, chunk)
		if err != nil {
			return nil, err
		}
		for ref, units := range unmarked {
			if f := chunkFacts[ref]; f != nil {
				f.Units = append(f.Units, units...)
			}
		}
		for ref, f := range chunkFacts {
			f.StepLineage, f.UnitLineage = lineageStepOf(f.Steps), lineageStepOf(f.Units)
			facts[ref] = f
		}
	}
	return facts, nil
}

// unmarkedUnitsOf are the lineage spans of the traces of the runs that carry no run mark, by the run each belongs to.
func unmarkedUnitsOf(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string][]stepRow, error) {
	out := map[string][]stepRow{}
	rows, err := loadUnmarkedUnits(ctx, tx, env, refs)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	traces := make([]string, len(rows))
	for i, r := range rows {
		traces[i] = r.TraceID
	}
	ofRun, err := loadRunOfSpans(ctx, tx, env, traces)
	if err != nil {
		return nil, err
	}
	for _, r := range withRun(rows, ofRun) {
		if r.PipelineRef != nil {
			out[*r.PipelineRef] = append(out[*r.PipelineRef], r)
		}
	}
	return out, nil
}

func lineageStepOf(rows []stepRow) []lineageStep {
	out := make([]lineageStep, len(rows))
	for i, r := range rows {
		out[i] = r.lineage()
	}
	return out
}

// readRunRows are the runs refs with their steps, status, failures and inputs not through.
func readRunRows(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string]*runRow, error) {
	out := map[string]*runRow{}
	if len(refs) == 0 {
		return out, nil
	}
	facts, err := readRunFacts(ctx, tx, env, refs)
	if err != nil {
		return nil, err
	}
	var allUnits []lineageStep
	for _, f := range facts {
		allUnits = append(allUnits, f.UnitLineage...)
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, candidatesOf(allUnits))
	if err != nil {
		return nil, err
	}
	lo := decideLineage(facts, artifacts)
	errs, names, err := loadRunExtras(ctx, tx, env, facts)
	if err != nil {
		return nil, err
	}
	for ref, f := range facts {
		out[ref] = buildRunRow(f, lo, errs[ref], parentNameOf(f, names))
	}
	return out, nil
}

func parentNameOf(f *runFacts, names map[string]string) *string {
	if f.ParentRef == nil {
		return nil
	}
	if n, ok := names[*f.ParentRef]; ok {
		return &n
	}
	return nil
}

// loadRunExtras are the errors of the runs and the names of their parents.
func loadRunExtras(ctx context.Context, tx db.TenantTx, env db.Environment, facts map[string]*runFacts) (map[string][]runError, map[string]string, error) {
	keys := make([]string, 0, len(facts))
	var parents []string
	for k, f := range facts {
		keys = append(keys, k)
		if f.ParentRef != nil {
			parents = append(parents, *f.ParentRef)
		}
	}
	errs, err := loadRunErrors(ctx, tx, env, keys)
	if err != nil {
		return nil, nil, err
	}
	names, err := loadRunNames(ctx, tx, env, parents)
	return errs, names, err
}

// pipelineConditions is what a query asks of the runs: the filter SQL decides and what is left to check once read.
type pipelineConditions struct {
	filter runPageFilter
	exact  exactFilter
}

func runConditions(q PipelinesQuery, unmarkedFailed []string) (pipelineConditions, error) {
	f := runPageFilter{From: &q.From, To: &q.To, UnmarkedFailed: unmarkedFailed}
	f.Name, f.Worker, f.Step = optText(q.Name), optText(q.Worker), optText(q.Step)
	if q.Q != "" {
		like := likeOf(q.Q)
		f.QLike = &like
	}
	if q.ArtifactKind != "" || q.ArtifactRef != "" {
		f.ArtifactKind, f.ArtifactRef = &q.ArtifactKind, &q.ArtifactRef
	}
	exact := exactFilter{Status: q.Status}
	if q.GroupBy != "" && q.Group != "" {
		if err := applyGroup(q, &f, &exact); err != nil {
			return pipelineConditions{}, err
		}
	}
	f.WantFailed = exact.Status == "failed" || exact.NotThrough
	return pipelineConditions{filter: f, exact: exact}, nil
}

// applyGroup narrows the filter to the group the query chose.
func applyGroup(q PipelinesQuery, f *runPageFilter, exact *exactFilter) error {
	switch q.GroupBy {
	case "name":
		f.GroupName = &q.Group
	case "worker":
		f.GroupWorker = &q.Group
	case "day":
		day, ok := validDay(q.Group)
		loc, okZone := zoneOf(q.TZ)
		if !ok || !okZone {
			return invalidGroup()
		}
		from, to := dayBounds(day, loc)
		f.DayFrom, f.DayTo = &from, &to
	case "status":
		switch q.Group {
		case "ok", "failed":
			exact.Status = q.Group
		case "notThrough":
			exact.NotThrough = true
		default:
			return invalidGroup()
		}
	}
	return nil
}

// failedUnmarkedFailed are the runs that may fail without a failed run span; read only when the query wants failed runs.
func failedUnmarkedFailed(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) ([]string, error) {
	wants := q.Status == "failed" || (q.GroupBy == "status" && (q.Group == "failed" || q.Group == "notThrough"))
	if !wants {
		return nil, nil
	}
	return loadUnmarkedFailedRuns(ctx, tx, env, &q.From, &q.To)
}

func (c pipelineConditions) needsRows() bool { return c.exact.Status != "" || c.exact.NotThrough }

type passingRun struct {
	row     *runRow
	orderAt string
}

// pageScan is the state of the rounds of a page of runs.
type pageScan struct {
	found []passingRun
	after *runCursor
	more  bool
}

// scanRound reads one batch of runs and keeps those that pass the exact filter; done is true when the scan ends.
func scanRound(ctx context.Context, tx db.TenantTx, env db.Environment, cond pipelineConditions, st *pageScan, take int) (done bool, err error) {
	batch := take
	if cond.needsRows() {
		batch = max(take*2, 50)
	}
	f := cond.filter
	f.After, f.Limit = st.after, &batch
	refs, err := loadRunPage(ctx, tx, env, f)
	if err != nil {
		return true, err
	}
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Ref
	}
	rows, err := readRunRows(ctx, tx, env, names)
	if err != nil {
		return true, err
	}
	for _, r := range refs {
		if row := rows[r.Ref]; row != nil && cond.exact.passes(row) {
			st.found = append(st.found, passingRun{row, r.OrderAt})
		}
	}
	if len(refs) == 0 || len(refs) < batch {
		st.more = false
		return true, nil
	}
	last := refs[len(refs)-1]
	c, _ := decodeRunCursor(encodedCursorText(last.OrderAt, last.Ref))
	st.after = &c
	st.more = true
	return len(st.found) >= take || !cond.needsRows(), nil
}

// nextCursorOf is the cursor after the page: past the last run shown, or past the last run read.
func nextCursorOf(st *pageScan, page []passingRun, limit int) *string {
	switch {
	case len(st.found) > limit && len(page) > 0:
		last := page[len(page)-1]
		return encodeRunCursor(last.orderAt, last.row.Ref)
	case st.more && st.after != nil:
		return encodeRunCursor(st.after.Text, st.after.Ref)
	}
	return nil
}

// listRuns is a page of runs, newest first. A filter on the exact status of a run reads runs in rounds until the
// page is full.
func listRuns(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) (PipelineRunPage, error) {
	st := &pageScan{}
	if q.Cursor != "" {
		c, ok := decodeRunCursor(q.Cursor)
		if !ok {
			return PipelineRunPage{}, invalidCursor()
		}
		st.after = &c
	}
	off, err := failedUnmarkedFailed(ctx, tx, env, q)
	if err != nil {
		return PipelineRunPage{}, err
	}
	cond, err := runConditions(q, off)
	if err != nil {
		return PipelineRunPage{}, err
	}
	for round := 0; round < maxListRounds; round++ {
		done, err := scanRound(ctx, tx, env, cond, st, q.Limit+1)
		if err != nil {
			return PipelineRunPage{}, err
		}
		if done {
			break
		}
	}
	page := st.found
	if len(page) > q.Limit {
		page = page[:q.Limit]
	}
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return PipelineRunPage{}, err
	}
	items := make([]PipelineRunSummary, len(page))
	for i, p := range page {
		items[i] = p.row.summary()
	}
	return PipelineRunPage{Items: items, NextCursor: nextCursorOf(st, page, q.Limit), Instrumented: instrumented}, nil
}

// encodedCursorText is a cursor of a position, so that it goes through the same validation as one from a client.
func encodedCursorText(text, ref string) string {
	if s := encodeRunCursor(text, ref); s != nil {
		return *s
	}
	return ""
}

// addToGroups counts a run in each group it belongs to.
func addToGroups(groups map[string]*PipelineRunGroup, r *runRow, groupBy string, loc *time.Location) {
	for _, key := range groupKeys(r, groupBy, loc) {
		g := groups[key]
		if g == nil {
			g = &PipelineRunGroup{Key: key, Label: groupLabel(groupBy, key)}
			groups[key] = g
		}
		g.Runs++
		if r.Status == "failed" {
			g.FailedRuns++
		}
		if r.NotThrough > 0 {
			g.NotThroughRuns++
		}
		if started := textOr(r.StartedISO, ""); started > g.LastStartedAt {
			g.LastStartedAt = started
		}
	}
}

func sortedGroups(groups map[string]*PipelineRunGroup) []PipelineRunGroup {
	ordered := make([]PipelineRunGroup, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, *g)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if c := collation.Compare(ordered[i].LastStartedAt, ordered[j].LastStartedAt); c != 0 {
			return c > 0
		}
		return collation.Compare(ordered[i].Key, ordered[j].Key) < 0
	})
	return ordered
}

// groupedRuns are the groups of the runs of the window, and whether more runs than the cap matched.
func groupedRuns(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery, groupBy string) (ordered []PipelineRunGroup, truncated bool, err error) {
	off, err := failedUnmarkedFailed(ctx, tx, env, q)
	if err != nil {
		return nil, false, err
	}
	cond, err := runConditions(q, off)
	if err != nil {
		return nil, false, err
	}
	g, err := groupRunsOf(ctx, tx, env, cond, q.TZ, groupBy)
	return g.ordered, g.truncated, err
}

// groupedRead is the runs of a grouped read (newest first), their rows and the groups they fall in.
type groupedRead struct {
	ordered   []PipelineRunGroup
	refs      []runPageEntry
	rows      map[string]*runRow
	truncated bool
}

// groupRunsOf reads the newest runs the conditions select (up to the cap) and groups them.
func groupRunsOf(ctx context.Context, tx db.TenantTx, env db.Environment, cond pipelineConditions, tz, groupBy string) (groupedRead, error) {
	limit := maxGroupRuns + 1
	f := cond.filter
	f.Limit = &limit
	refs, err := loadRunPage(ctx, tx, env, f)
	if err != nil {
		return groupedRead{}, err
	}
	names := make([]string, 0, len(refs))
	for _, r := range refs[:min(len(refs), maxGroupRuns)] {
		names = append(names, r.Ref)
	}
	rows, err := readRunRows(ctx, tx, env, names)
	if err != nil {
		return groupedRead{}, err
	}
	loc, _ := zoneOf(tz)
	if loc == nil {
		loc = time.UTC
	}
	groups := map[string]*PipelineRunGroup{}
	for _, name := range names {
		if r := rows[name]; r != nil && cond.exact.passes(r) {
			addToGroups(groups, r, groupBy, loc)
		}
	}
	return groupedRead{ordered: sortedGroups(groups), refs: refs, rows: rows, truncated: len(refs) > maxGroupRuns}, nil
}

func listRunGroups(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) (PipelineGroupPage, error) {
	ordered, truncated, err := groupedRuns(ctx, tx, env, q, q.GroupBy)
	if err != nil {
		return PipelineGroupPage{}, err
	}
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return PipelineGroupPage{}, err
	}
	shown := ordered
	if len(shown) > maxRunGroups {
		shown = shown[:maxRunGroups]
	}
	return PipelineGroupPage{Groups: shown, GroupsTruncated: len(ordered) > maxRunGroups || truncated, Instrumented: instrumented}, nil
}

// PipelineRuns is the runs of the environment: the groups when the query groups with no group chosen, else a page.
func (s *Service) PipelineRuns(ctx context.Context, c tenant.Context, environmentID string, q PipelinesQuery) (runs *PipelineRunPage, groups *PipelineGroupPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		if q.GroupBy != "" && q.Group == "" {
			g, err := listRunGroups(ctx, tx, env, q)
			groups = &g
			return err
		}
		r, err := listRuns(ctx, tx, env, q)
		runs = &r
		return err
	})
	return runs, groups, err
}

// PipelineFacets are the names, workers, steps and artifact kinds of the environment.
func (s *Service) PipelineFacets(ctx context.Context, c tenant.Context, environmentID string) (out PipelineFacets, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		names, workers, steps, kinds, err := loadFacets(ctx, tx, env, maxFacetValues+1)
		if err != nil {
			return err
		}
		cut := func(v []string) []string {
			if len(v) > maxFacetValues {
				return v[:maxFacetValues]
			}
			if v == nil {
				return []string{}
			}
			return v
		}
		out = PipelineFacets{Names: cut(names), Workers: cut(workers), Steps: cut(steps), ArtifactKinds: cut(kinds)}
		for _, v := range [][]string{names, workers, steps, kinds} {
			if len(v) > maxFacetValues {
				out.Truncated = true
			}
		}
		return nil
	})
	return out, err
}

// runSteps are the steps of a run (at most maxRunSteps), their artifacts and the step each runs in.
type runSteps struct {
	run       *runRow
	steps     []stepRow
	truncated bool
	artifacts map[int64]*stepArtifacts
	traces    map[string]*labeledTrace
	parents   map[string]*string
}

func enclosingStep(step stepRow, same []stepRow) *stepRow {
	if step.StartedText == nil || step.EndedText == nil {
		return nil
	}
	var containers []stepRow
	for _, x := range same {
		if x.SpanID != step.SpanID && x.StartedText != nil && x.EndedText != nil && *x.StartedText <= *step.StartedText && *x.EndedText >= *step.EndedText {
			containers = append(containers, x)
		}
	}
	if len(containers) == 0 {
		return nil
	}
	sort.SliceStable(containers, func(i, j int) bool {
		a, b := containers[i], containers[j]
		if c := collation.Compare(*a.StartedText, *b.StartedText); c != 0 {
			return c > 0
		}
		if c := collation.Compare(*a.EndedText, *b.EndedText); c != 0 {
			return c < 0
		}
		return collation.Compare(a.SpanID, b.SpanID) < 0
	})
	return &containers[0]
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
	return &runSteps{run: run, steps: steps, truncated: len(run.Steps) > maxRunSteps, artifacts: artifacts, traces: traces,
		parents: stepParents(steps, steps, traces)}, nil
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

func declaredOfStep(r stepRow) map[string]string {
	out := map[string]string{}
	for k, v := range map[string]*string{
		semconv.SourceID: r.StepSourceID, semconv.SourceVersion: r.StepVersionLabel, semconv.SourceHash: r.StepVersionHash,
		semconv.ChunkerVersion: r.StepChunkerVer, semconv.EmbedModel: r.StepEmbedModel, semconv.IDMode: r.StepIDMode,
	} {
		if v != nil {
			out[k] = *v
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
	detail := PipelineRunDetail{PipelineRunSummary: run.summary(), RunErrors: []PipelineRunError{}, Children: []PipelineRunSummary{},
		Steps: make([]StepView, 0, len(loaded.steps)), StepsTruncated: loaded.truncated}
	for _, ref := range childRefs {
		if c := children[ref]; c != nil {
			detail.Children = append(detail.Children, c.summary())
		}
	}
	for _, e := range run.RunErrors {
		detail.RunErrors = append(detail.RunErrors, PipelineRunError{Type: e.Type, Message: e.Message, Time: e.Time, Span: spanLinkOf(env.EnvironmentID, e.TraceID, e.SpanID)})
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
			TraceID: st.TraceID, SpanID: st.SpanID, Declared: declaredOfStep(st), Span: spanLinkOf(env.EnvironmentID, st.TraceID, st.SpanID),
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
	sort.SliceStable(out, func(i, j int) bool {
		a, b := textOr(out[i].StartedText, ""), textOr(out[j].StartedText, "")
		if c := collation.Compare(a, b); c != 0 {
			return c < 0
		}
		return collation.Compare(out[i].SpanID, out[j].SpanID) < 0
	})
	return out
}

// graphStepOf is a step or a record write as the graph model reads it.
func graphStepOf(run *runRow, s stepRow, a *stepArtifacts, name string, parent *string, writer bool) graphStep {
	l := s.lineage()
	if a == nil {
		a = &stepArtifacts{}
	}
	g := graphStep{TraceID: s.TraceID, SpanID: s.SpanID, Name: name, ParentSpanID: parent, Writer: writer, Failed: l.Failed,
		Superseded: run.Superseded[s.ID], StartedText: s.StartedText, StartedISO: s.StartedISO, EndedText: s.EndedText,
		EndedISO: s.EndedISO, ServiceName: s.ServiceName}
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
	for _, w := range writers {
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

// PipelineRunGraph is the step graph of a run.
func (s *Service) PipelineRunGraph(ctx context.Context, c tenant.Context, environmentID, runRef string) (out PipelineRunGraph, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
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
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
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
			b, _ := json.Marshal(next)
			cur := base64.RawURLEncoding.EncodeToString(b)
			out.NextCursor = &cur
		}
		return nil
	})
	return out, err
}

// PipelineRunItemPath is the path of one item inside a run; NOT_FOUND when the run or the item is not there.
func (s *Service) PipelineRunItemPath(ctx context.Context, c tenant.Context, environmentID, runRef, kind, ref string, version *string) (out RunItemPath, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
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
		path := model.itemPath(pathStart{Kind: kind, Ref: ref, Version: version}, maxPathItems)
		if path == nil {
			return apierr.NewNotFound("Item not found")
		}
		execs := make([]RunPathExecutionView, len(path.Executions))
		for i, e := range path.Executions {
			execs[i] = RunPathExecutionView{Node: e.Node, TraceID: e.TraceID, SpanID: e.SpanID, Span: spanLinkOf(env.EnvironmentID, e.TraceID, e.SpanID)}
		}
		out = RunItemPath{Nodes: path.Nodes, Edges: path.Edges, Items: path.Items, Executions: execs, Ends: path.Ends, Truncated: path.Truncated || truncated}
		return nil
	})
	return out, err
}
