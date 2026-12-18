package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// stepsNaming are the steps that name any of the wanted versions on the given sides: the spans whose child rows match
// (index on kind and ref), then their latest versions and what those versions name now.
func stepsNaming(ctx context.Context, tx db.TenantTx, env db.Environment, wanted []versionRef, directions, runs []string) ([]*walkStep, bool, error) {
	if len(wanted) == 0 {
		return nil, false, nil
	}
	found, err := loadHopSpans(ctx, tx, env, wanted, directions, runs, maxHopSpans+1)
	if err != nil {
		return nil, false, err
	}
	cut := len(found) > maxHopSpans
	spans := found[:min(len(found), maxHopSpans)]
	if len(spans) == 0 {
		return nil, cut, nil
	}
	steps, err := stepsOfSpans(ctx, tx, env, spans, runs)
	return steps, cut, err
}

func distinct[T comparable](items []T, key func(T) string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, it := range items {
		if k := key(it); !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// stepsOfSpans reads the latest versions of the spans and the artifacts they name; a worker's span with no run mark
// takes the run of its trace, so the retry rule sees it.
func stepsOfSpans(ctx context.Context, tx db.TenantTx, env db.Environment, spans []hopSpan, runs []string) ([]*walkStep, error) {
	rows, err := loadStepRowsOfSpans(ctx, tx, env,
		distinct(spans, func(s hopSpan) string { return s.TraceID }), distinct(spans, func(s hopSpan) string { return s.SpanID }))
	if err != nil {
		return nil, err
	}
	var needRun []string
	for _, r := range rows {
		if runs != nil || r.PipelineRef == nil {
			needRun = append(needRun, r.TraceID)
		}
	}
	ofRun, err := loadRunOfSpans(ctx, tx, env, needRun)
	if err != nil {
		return nil, err
	}
	wantedPairs := map[string]bool{}
	for _, s := range spans {
		wantedPairs[s.TraceID+"/"+s.SpanID] = true
	}
	var kept []stepRow
	for _, r := range rows {
		if wantedPairs[r.TraceID+"/"+r.SpanID] && inRuns(r, runs, ofRun) {
			kept = append(kept, r)
		}
	}
	latest := withRun(kept, ofRun)
	return withArtifacts(ctx, tx, env, latest)
}

func inRuns(r stepRow, runs []string, ofRun map[string]runOfSpan) bool {
	if runs == nil {
		return true
	}
	f := ofRun[r.TraceID]
	if f == nil {
		return false
	}
	run := f(r.SpanID)
	return run != nil && hasString(runs, *run)
}

// withArtifacts pairs each row with what it names; a row that names nothing is not a step of the walk.
func withArtifacts(ctx context.Context, tx db.TenantTx, env db.Environment, rows []stepRow) ([]*walkStep, error) {
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, ids)
	if err != nil {
		return nil, err
	}
	var out []*walkStep
	for _, r := range rows {
		if a := artifacts[r.ID]; a != nil {
			out = append(out, &walkStep{row: r, step: r.lineage(), artifacts: *a})
		}
	}
	return out, nil
}

// walkResult is the edges the walk found and whether a limit left some out.
type walkResult struct {
	edges []walkEdge
	cut   bool
}

// walker is the state of a walk: the edges, the ones seen and the frontier.
type walker struct {
	edges    []walkEdge
	seen     map[string]bool
	visited  map[string]bool
	frontier []versionRef
	back     bool
	runs     []string
}

func (w *walker) named() []string {
	if w.back {
		return []string{"output"}
	}
	return []string{"input", "document"}
}

func (w *walker) hit(v versionRef) bool {
	for _, f := range w.frontier {
		if sameVersionOf(f, versionOnly(v)) {
			return true
		}
	}
	return false
}

// level takes the edges of the steps one level reads and moves the frontier to the far ends.
func (w *walker) level(steps []*walkStep, depth int) {
	var next []versionRef
	lv := walkLevel{steps: steps, depth: depth, add: edgeSink(&w.edges, w.seen, w.visited, &next), hit: w.hit}
	for _, s := range steps {
		if w.back {
			walkBackward(s, lv)
		} else {
			walkForward(s, lv)
		}
	}
	w.frontier = next
}

// walk is the walk, one bounded read per level. Backward: the steps that output the frontier, their inputs that reach
// those outputs and the document an upsert names for chunks no chunk step names. Forward: the mirror image.
func walk(ctx context.Context, tx db.TenantTx, env db.Environment, direction string, starts []versionRef, depth int, runs []string) (walkResult, error) {
	w := &walker{seen: map[string]bool{}, visited: map[string]bool{}, frontier: append([]versionRef(nil), starts...), back: direction == "backward", runs: runs}
	for _, s := range starts {
		w.visited[keyOf(s)] = true
	}
	spansCut := false
	for d := 1; d <= depth && len(w.frontier) > 0; d++ {
		steps, cut, err := stepsNaming(ctx, tx, env, w.frontier, w.named(), runs)
		if err != nil {
			return walkResult{}, err
		}
		spansCut = spansCut || cut
		w.level(steps, d)
		if len(w.edges) > maxHops {
			return walkResult{w.edges, true}, nil
		}
	}
	return walkResult{w.edges, spansCut}, nil
}
