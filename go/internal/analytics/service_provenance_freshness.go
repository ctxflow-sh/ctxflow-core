package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// chainInput is what the verdict of a chain needs of the read and of the walk.
type chainInput struct {
	steps     []*walkStep
	readAt    *readAt
	walkCut   bool
	ambiguous bool
	nodes     []stateNode
}

// chainResult is the freshness of the chain and the verdict of each node at the read.
type chainResult struct {
	freshness ChainFreshness
	atRead    map[string]AtRead
}

// chainOf is the freshness of the chain; only for the graph of an item walked backward in an instrumented environment.
func chainOf(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery, instrumented bool, in chainInput) (*chainResult, error) {
	if q.Start != "item" || q.walkDirection() != "backward" || !instrumented {
		return nil, nil
	}
	r, err := chainFreshness(ctx, tx, env, in)
	return &r, err
}

func readISO(r *readAt) *string {
	if r == nil {
		return nil
	}
	return &r.ISO
}

// chainFreshness is the verdict of the chain and of each node at the read. Order of the rules: an ambiguous item; no
// time of the read; a stale node; a walk cut or more than maxChainNodes nodes; a node that cannot be ordered; no node
// with a version; otherwise current.
func chainFreshness(ctx context.Context, tx db.TenantTx, env db.Environment, in chainInput) (chainResult, error) {
	base := ChainFreshness{At: readISO(in.readAt), StaleNodeIDs: []string{}, Gaps: []ChainGap{}}
	if in.ambiguous {
		base.State, base.Reason = stateUnknown, "ambiguous_item"
		return chainResult{freshness: base, atRead: map[string]AtRead{}}, nil
	}
	gaps, err := gapsOf(ctx, tx, env, in.steps)
	if err != nil {
		return chainResult{}, err
	}
	base.Gaps = gaps
	if in.readAt == nil {
		base.State, base.Reason = stateUnknown, reasonNoRead
		return chainResult{freshness: base, atRead: map[string]AtRead{}}, nil
	}
	judged := closestNodes(in.nodes)
	atRead, err := statesOfNodes(ctx, tx, env, judged, &in.readAt.Exact, false)
	if err != nil {
		return chainResult{}, err
	}
	var verdicts []nodeVerdict
	for _, n := range judged {
		if v, ok := atRead[n.Key]; ok {
			verdicts = append(verdicts, nodeVerdict{Key: n.Key, AtRead: v})
		}
	}
	state, reason, stale, unjudged := chainOutcome(verdicts, len(in.nodes), in.walkCut)
	base.State, base.Reason, base.Unjudged = state, reason, unjudged
	if stale != nil {
		base.StaleNodeIDs = stale
	}
	return chainResult{freshness: base, atRead: atRead}, nil
}

// gapsOf are the failed steps of the runs of the steps the walk met with inputs that did not get through.
func gapsOf(ctx context.Context, tx db.TenantTx, env db.Environment, walked []*walkStep) ([]ChainGap, error) {
	var runs []string
	for _, w := range walked {
		if w.row.PipelineRef != nil {
			runs = append(runs, *w.row.PipelineRef)
		}
	}
	runs = slicesx.Distinct(runs, slicesx.Self)
	// A run is its traces (a worker's spans carry no mark); a step with no run joins the others of its trace.
	traces := slicesx.Distinct(walked, func(w *walkStep) string { return w.row.TraceID })
	if len(runs) == 0 && len(traces) == 0 {
		return []ChainGap{}, nil
	}
	rows, err := loadStepUnits(ctx, tx, env, runs, traces)
	if err != nil {
		return nil, err
	}
	steps, artifacts, err := unitsWithRun(ctx, tx, env, rows)
	if err != nil {
		return nil, err
	}
	spanRef := map[int64]string{}
	for _, r := range rows {
		spanRef[r.ID] = r.SpanRef
	}
	return chainGapsOf(steps, artifacts, spanRef), nil
}

// unitsWithRun are the steps and lineage spans of the rows, each with the run its trace gives it, and what they name.
func unitsWithRun(ctx context.Context, tx db.TenantTx, env db.Environment, rows []stepRow) ([]lineageStep, map[int64]*stepArtifacts, error) {
	var unmarked []string
	for _, r := range rows {
		if r.PipelineRef == nil {
			unmarked = append(unmarked, r.TraceID)
		}
	}
	ofRun, err := loadRunOfSpans(ctx, tx, env, unmarked)
	if err != nil {
		return nil, nil, err
	}
	var units []stepRow
	for _, r := range rows {
		if r.IsStep || r.StepKind != nil {
			units = append(units, r)
		}
	}
	var steps []lineageStep
	for _, r := range withRun(units, ofRun) {
		steps = append(steps, r.lineage())
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, candidatesOf(steps))
	return steps, artifacts, err
}

// consumerNodeOf is the shallowest node of the graph a retrieved item stands for, given the hash it carries.
func consumerNodeOf(versions *ordered[*versionNode], r consumerRow, hash *string) (string, *versionNode) {
	var best *versionNode
	bestID := ""
	for _, id := range versions.keys {
		n := versions.m[id]
		if n.Kind != r.Kind || n.Ref != r.ItemRef {
			continue
		}
		if n.VersionKey != "" && hash != nil && n.VersionKey != "h:"+*hash {
			continue
		}
		if best == nil || n.depth < best.depth {
			best, bestID = n, id
		}
	}
	return bestID, best
}

// turnOfSpan is the turn the labeller gives a span of a trace, nil when it has none.
func turnOfSpan(t *labeledTrace, spanID string) *trace.Turn {
	if t == nil {
		return nil
	}
	id := t.Labels.Spans[spanID].Turn.Value
	if id == nil {
		return nil
	}
	return labeledTurn(t.Labels, *id)
}

// labeledTurn is the turn of the labelled trace that starts at the span, nil when there is none.
func labeledTurn(labels trace.Labels, turnSpanID string) *trace.Turn {
	for i := range labels.Turns {
		if labels.Turns[i].TurnSpanID == turnSpanID {
			return &labels.Turns[i]
		}
	}
	return nil
}

// graphItems are the chunk and record nodes of the graph.
func graphItems(versions *ordered[*versionNode]) *ordered[*versionNode] {
	out := newOrdered[*versionNode]()
	for _, id := range versions.keys {
		if isGraphKind(versions.m[id].Kind) {
			out.set(id, versions.m[id])
		}
	}
	return out
}

// readConsumers are the turns that read a chunk or record of the graph (the last hop of a forward walk): the retrieved
// items that name it (span_document, by item id), their spans' latest versions, and the turn the labeller gives each span.
func readConsumers(ctx context.Context, tx db.TenantTx, env db.Environment, versions *ordered[*versionNode]) ([]consumption, bool, error) {
	nodes := graphItems(versions)
	if nodes.size() == 0 {
		return nil, false, nil
	}
	refs := slicesx.Distinct(nodes.values(), func(n *versionNode) string { return n.Ref })
	raw, err := loadConsumers(ctx, tx, env, refs, maxConsumers*4+1)
	if err != nil {
		return nil, false, err
	}
	traces, err := loadLabeledTraces(ctx, tx, env, slicesx.Distinct(raw, func(r consumerRow) string { return r.TraceID }))
	if err != nil {
		return nil, false, err
	}
	out, cut := consumptionsOfRows(env.EnvironmentID, nodes, raw, traces)
	return out, cut || len(raw) > maxConsumers*4, nil
}

func consumptionsOfRows(environmentID string, nodes *ordered[*versionNode], raw []consumerRow, traces map[string]*labeledTrace) ([]consumption, bool) {
	var out []consumption
	seen := map[string]bool{}
	for _, r := range raw {
		turn := turnOfSpan(traces[r.TraceID], r.SpanID)
		if turn == nil {
			continue
		}
		hash := r.TextHash
		if hash == nil {
			hash = r.ContentHash
		}
		id, hit := consumerNodeOf(nodes, r, hash)
		if hit == nil {
			continue
		}
		node := turnNodeOf(environmentID, r.TraceID, *turn)
		if key := id + "|" + node.ID; !seen[key] {
			if len(out) >= maxConsumers {
				return out, true
			}
			seen[key] = true
			out = append(out, consumption{nodeID: id, turn: node, match: consumerMatch(hit, hash)})
		}
	}
	return out, false
}

func consumerMatch(n *versionNode, hash *string) string {
	if n.VersionKey != "" && hash != nil {
		return "version"
	}
	return "artifact"
}
