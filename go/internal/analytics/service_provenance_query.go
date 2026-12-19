package analytics

import (
	"context"
	"regexp"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// ProvenanceQuery is the start of a provenance graph and how far to walk: a read item (turn, call, rank), an artifact
// (kind, ref, version) or a pipeline run.
type ProvenanceQuery struct {
	Start      string // item, run or artifact
	Turn, Call string
	Rank       int
	Run        string
	Kind, Ref  string
	Version    *string
	Direction  string // "" for the default of the start
	Depth      int
	Expand     []string
}

// walkDirection is the direction asked for, else backward from an item or an artifact and forward from a run.
func (q ProvenanceQuery) walkDirection() string {
	switch {
	case q.Direction != "":
		return q.Direction
	case q.Start == "run":
		return "forward"
	}
	return "backward"
}

// readAt is when an item was read: ISO for the response and exact text for SQL.
type readAt struct{ ISO, Exact string }

// resolvedStart is the start nodes of a query and what the start says of the item read.
type resolvedStart struct {
	starts     []versionRef
	startsCut  int
	stepsCut   bool
	runs       []string // the runs whose steps the walk may take; nil for every run
	startMatch *string
	itemTurn   *TurnNode
	readAt     *readAt
}

func notFoundOf(what string) error { return apierr.NewNotFound(what + " not found") }

var provTurnRefPattern = regexp.MustCompile(`^([0-9a-fA-F]+)-([0-9a-fA-F]+)$`)

// resolvedTurn is the turn a ref names: its trace and the turn the labeller found.
type resolvedTurn struct {
	traceID string
	turn    trace.Turn
}

// resolveTurn is the turn a ref names, or nil when the environment has no such turn.
func resolveTurn(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) (*resolvedTurn, error) {
	m := provTurnRefPattern.FindStringSubmatch(ref)
	if m == nil {
		return nil, nil
	}
	traces, err := loadLabeledTraces(ctx, tx, env, []string{m[1]})
	if err != nil {
		return nil, err
	}
	if t := traces[m[1]]; t != nil {
		for _, turn := range t.Labels.Turns {
			if turn.TurnSpanID == m[2] {
				return &resolvedTurn{m[1], turn}, nil
			}
		}
	}
	return nil, nil
}

// turnNodeOf is the node of a turn the labeller found: nothing but ids, rank unknown.
func turnNodeOf(environmentID, traceID string, t trace.Turn) TurnNode {
	n := TurnNode{ID: "turn:" + traceID + "-" + t.TurnSpanID, Type: "turn", TurnRef: traceID + "-" + t.TurnSpanID}
	if t.Conversation.Value != nil {
		n.ConversationRef = strp(wire.StableRef(environmentID, *t.Conversation.Value))
	}
	if t.StartedAt != nil {
		n.StartedAt = strp(wire.ISO(*t.StartedAt))
	}
	return n
}

func readAtOf(c *callRow) *readAt {
	if c.StartedISO == nil || c.StartedText == nil {
		return nil
	}
	return &readAt{ISO: *c.StartedISO, Exact: *c.StartedText}
}

// itemStart is the start of an item query: the artifact the retrieved item stands for and the turn that read it.
func itemStart(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery) (resolvedStart, error) {
	turn, err := resolveTurn(ctx, tx, env, q.Turn)
	if err != nil {
		return resolvedStart{}, err
	}
	if turn == nil {
		return resolvedStart{}, notFoundOf("Turn")
	}
	call, err := loadCall(ctx, tx, env, turn.traceID, q.Call)
	if err != nil {
		return resolvedStart{}, err
	}
	if call == nil {
		return resolvedStart{}, notFoundOf("Tool call")
	}
	item, err := loadItem(ctx, tx, env, call.ID, q.Rank)
	if err != nil {
		return resolvedStart{}, err
	}
	if item == nil {
		return resolvedStart{}, notFoundOf("Item")
	}
	tn := turnNodeOf(env.EnvironmentID, turn.traceID, turn.turn)
	res := resolvedStart{itemTurn: &tn, readAt: readAtOf(call), startMatch: strp("none")}
	return itemStarts(ctx, tx, env, item, res)
}

func isGraphKind(kind string) bool { return kind == "chunk" || kind == "record" }

// itemStarts are the start nodes of the item: its declared version, else the versions live now.
func itemStarts(ctx context.Context, tx db.TenantTx, env db.Environment, item *itemRow, res resolvedStart) (resolvedStart, error) {
	if !isGraphKind(item.Kind) {
		return res, nil
	}
	named, err := loadIsNamed(ctx, tx, env, item.Kind, item.ItemRef)
	if err != nil || !named {
		return res, err
	}
	hash := item.TextHash
	if hash == nil {
		hash = item.ContentHash
	}
	if key := itemVersionKey(item.Kind, item.Version, hash); key != "" {
		res.starts, res.startMatch = []versionRef{{Kind: item.Kind, Ref: item.ItemRef, VersionKey: key}}, strp("version")
		return res, nil
	}
	writes, err := loadWrites(ctx, tx, env, []versionRef{{Kind: item.Kind, Ref: item.ItemRef}})
	if err != nil {
		return res, err
	}
	live := liveVersionsOf(writes[item.Kind+keySep+item.ItemRef])
	res.starts = liveStarts(item, live)
	res.startMatch = strp(liveMatchOf(len(live)))
	return res, nil
}

func liveStarts(item *itemRow, live []string) []versionRef {
	if len(live) == 0 {
		return []versionRef{{Kind: item.Kind, Ref: item.ItemRef}}
	}
	out := make([]versionRef, len(live))
	for i, v := range live {
		out[i] = versionRef{Kind: item.Kind, Ref: item.ItemRef, VersionKey: v}
	}
	return out
}

// artifactStart is the start of an artifact query. A version key that names no version of the artifact is a 404.
func artifactStart(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery) (versionRef, error) {
	keys, err := loadArtifactVersions(ctx, tx, env, q.Kind, q.Ref)
	if err != nil {
		return versionRef{}, err
	}
	if len(keys) == 0 {
		return versionRef{}, notFoundOf("Artifact")
	}
	if q.Version != nil && !hasString(keys, *q.Version) {
		return versionRef{}, notFoundOf("Version")
	}
	// With no version: the newest one the steps name (a plain value has none: "").
	version := ""
	if q.Version != nil {
		version = *q.Version
	} else {
		for _, k := range keys {
			if k != "" {
				version = k
				break
			}
		}
	}
	return versionRef{Kind: q.Kind, Ref: q.Ref, VersionKey: version}, nil
}

// runEndsOf are the input-only and the output-only ends of the steps of a run.
func runEndsOf(rows []stepRow, artifacts map[int64]*stepArtifacts) (ins, outs []runEnd) {
	for _, r := range rows {
		a := artifacts[r.ID]
		if a == nil {
			continue
		}
		for _, e := range stepEdges(r.lineage(), *a) {
			if e.Input != nil && e.Output == nil {
				ins = append(ins, runEnd{r.ID, versionOnly(*e.Input)})
			}
			if e.Output != nil && e.Input == nil {
				outs = append(outs, runEnd{r.ID, versionOnly(*e.Output)})
			}
		}
	}
	return ins, outs
}

// stepsOfRun are the steps and lineage spans the run owns, in start order (the first maxHopSpans are kept) and how
// many it has.
func stepsOfRun(ctx context.Context, tx db.TenantTx, env db.Environment, runRef string) (kept []stepRow, total int, err error) {
	inTraces, err := loadStepUnits(ctx, tx, env, []string{runRef}, nil)
	if err != nil {
		return nil, 0, err
	}
	ofRun, err := loadRunOfSpans(ctx, tx, env, slicesx.Distinct(inTraces, func(r stepRow) string { return r.TraceID }))
	if err != nil {
		return nil, 0, err
	}
	var all []stepRow
	for _, r := range inTraces {
		if f := ofRun[r.TraceID]; f != nil {
			if run := f(r.SpanID); run != nil && *run == runRef {
				all = append(all, r)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if c := collation.Compare(textOr(all[i].StartedText, ""), textOr(all[j].StartedText, "")); c != 0 {
			return c < 0
		}
		return collation.Compare(all[i].SpanRef, all[j].SpanRef) < 0
	})
	return all[:min(len(all), maxHopSpans)], len(all), nil
}

type runStartResult struct {
	starts   []versionRef
	cut      int
	stepsCut bool
}

// runStart is the start of a run query. Forward: the artifacts the run takes from outside and the ones its entry steps
// produce; backward: the artifacts it leaves unused and the inputs of its exit steps. With none of those (a closed
// cycle), every artifact of the run.
func runStart(ctx context.Context, tx db.TenantTx, env db.Environment, runRef, direction string) (runStartResult, error) {
	known, err := loadRunKnown(ctx, tx, env, runRef)
	if err != nil {
		return runStartResult{}, err
	}
	if !known {
		return runStartResult{}, notFoundOf("Run")
	}
	rows, total, err := stepsOfRun(ctx, tx, env, runRef)
	if err != nil {
		return runStartResult{}, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, ids)
	if err != nil {
		return runStartResult{}, err
	}
	ins, outs := runEndsOf(rows, artifacts)
	picked := pickRunStarts(direction, ins, outs)
	if len(picked) == 0 {
		for _, e := range append(append([]runEnd(nil), ins...), outs...) {
			picked = append(picked, e.v)
		}
	}
	sorted := uniqueSorted(picked)
	return runStartResult{starts: sorted[:min(len(sorted), maxRunStarts)], cut: max(0, len(sorted)-maxRunStarts), stepsCut: total > maxHopSpans}, nil
}

func uniqueSorted(versions []versionRef) []versionRef {
	byKey := map[string]versionRef{}
	for _, v := range versions {
		byKey[keyOf(v)] = v
	}
	out := make([]versionRef, 0, len(byKey))
	for _, v := range byKey {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return collation.Compare(keyOf(out[i]), keyOf(out[j])) < 0 })
	return out
}

// runFamily is the run and its child runs, a level at a time: at most maxRunChildren of each level and maxRunDepth
// levels. cut says a limit left child runs out.
func runFamily(ctx context.Context, tx db.TenantTx, env db.Environment, runRef string) (runs []string, cut bool, err error) {
	family := []string{runRef}
	level := []string{runRef}
	for d := 0; d < maxRunDepth && len(level) > 0; d++ {
		rows, err := loadRunChildren(ctx, tx, env, level, family, maxRunChildren+1)
		if err != nil {
			return nil, false, err
		}
		cut = cut || len(rows) > maxRunChildren
		level = rows[:min(len(rows), maxRunChildren)]
		family = append(family, level...)
	}
	// The last level may still have child runs below it: one probe says so.
	if len(level) > 0 && !cut {
		below, err := loadRunChildren(ctx, tx, env, level, family, 1)
		if err != nil {
			return nil, false, err
		}
		cut = len(below) > 0
	}
	return family, cut, nil
}

// resolveStart is the start nodes of a query by its kind: a read item, an artifact or a run.
func resolveStart(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery, direction string) (resolvedStart, error) {
	switch q.Start {
	case "item":
		return itemStart(ctx, tx, env, q)
	case "artifact":
		start, err := artifactStart(ctx, tx, env, q)
		return resolvedStart{starts: []versionRef{start}}, err
	}
	run, err := runStart(ctx, tx, env, q.Run, direction)
	if err != nil {
		return resolvedStart{}, err
	}
	family, cut, err := runFamily(ctx, tx, env, q.Run)
	return resolvedStart{starts: run.starts, startsCut: run.cut, stepsCut: run.stepsCut || cut, runs: family}, err
}
