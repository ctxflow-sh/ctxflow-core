package analytics

import (
	"context"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ProvenanceStart is how the start item resolved; nil for a start that is no item.
type ProvenanceStart struct {
	Match *string `json:"match" nullable:"true" enum:"version,live,ambiguous,artifact,none"`
}

// ProvenanceBounds says where the walk stopped.
type ProvenanceBounds struct {
	Depth        int  `json:"depth"`
	DepthReached bool `json:"depthReached"`
	HopsCut      bool `json:"hopsCut"`
	NodesCut     int  `json:"nodesCut"`
}

// ProvenanceResult is the chain of an item, an artifact or a pipeline run. It holds no content: ids, versions, declared
// names, counts and states.
type ProvenanceResult struct {
	Direction    string           `json:"direction" enum:"backward,forward"`
	Nodes        []provNode       `json:"nodes"`
	Edges        []ProvenanceEdge `json:"edges"`
	Start        ProvenanceStart  `json:"start"`
	Bounds       ProvenanceBounds `json:"bounds"`
	Instrumented bool             `json:"instrumented"`
	Chain        *ChainFreshness  `json:"chain" nullable:"true"`
}

// Provenance is the provenance graph of the query. NOT_FOUND for a turn, call, item, run, artifact or version that does
// not exist in the environment. An item that is in no graph gives no nodes and start.match "none".
func (s *Service) Provenance(ctx context.Context, c tenant.Context, environmentID string, q ProvenanceQuery) (out ProvenanceResult, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		out, err = readProvenance(ctx, tx, env, q)
		return err
	})
	return out, err
}

func readProvenance(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery) (ProvenanceResult, error) {
	direction := q.walkDirection()
	res, err := resolveStart(ctx, tx, env, q, direction)
	if err != nil {
		return ProvenanceResult{}, err
	}
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return ProvenanceResult{}, err
	}
	out := ProvenanceResult{
		Direction: direction, Nodes: []provNode{}, Edges: []ProvenanceEdge{}, Start: ProvenanceStart{Match: res.startMatch},
		Bounds: ProvenanceBounds{Depth: q.Depth}, Instrumented: instrumented,
	}
	if len(res.starts) == 0 {
		return out, nil
	}
	// One level more than depth only tells depthReached; a limit hit there cuts nothing asked for.
	walked, err := walk(ctx, tx, env, direction, res.starts, q.Depth+1, res.runs)
	if err != nil {
		return ProvenanceResult{}, err
	}
	return assembleProvenance(ctx, tx, env, q, res, walked, out)
}

// boundedEdges are the edges within the depth and the hop limit.
func boundedEdges(walked walkResult, depth int) (rows []walkEdge, reached, over bool) {
	for _, e := range walked.edges {
		if e.depth <= depth {
			rows = append(rows, e)
		} else {
			reached = true
		}
	}
	over = len(rows) > maxHops
	return rows[:min(len(rows), maxHops)], reached, over
}

func assembleProvenance(ctx context.Context, tx db.TenantTx, env db.Environment, q ProvenanceQuery, res resolvedStart, walked walkResult, out ProvenanceResult) (ProvenanceResult, error) {
	rows, depthReached, over := boundedEdges(walked, q.Depth)
	hopsCut := over || walked.cut || res.stepsCut
	graph := graphOfEdges(env.EnvironmentID, rows, out.Direction, res.starts)
	d, stepList, stateNodes, err := draftOf(ctx, tx, env, graph)
	if err != nil {
		return ProvenanceResult{}, err
	}
	if res.startMatch != nil && *res.startMatch == "ambiguous" {
		markAmbiguousStarts(d, len(res.starts))
	}
	consumed, readCut, err := consumptionsOf(ctx, tx, env, graph, out.Direction, res)
	if err != nil {
		return ProvenanceResult{}, err
	}
	hopsCut = hopsCut || readCut
	addConsumptions(d, consumed, out.Direction)
	d.edges = edgesWithEnds(d)
	fresh, err := chainOf(ctx, tx, env, q, out.Instrumented, chainInput{
		steps: stepList, readAt: res.readAt,
		walkCut: depthReached || hopsCut, ambiguous: res.startMatch != nil && *res.startMatch == "ambiguous", nodes: stateNodes,
	})
	if err != nil {
		return ProvenanceResult{}, err
	}
	if fresh != nil {
		applyAtRead(d, fresh.atRead)
	}
	nodesCut := capGraph(d, q.Expand, res)
	out.Nodes, out.Edges = sortedGraph(d)
	out.Bounds = ProvenanceBounds{Depth: q.Depth, DepthReached: depthReached, HopsCut: hopsCut, NodesCut: nodesCut}
	if fresh != nil {
		out.Chain = &fresh.freshness
	}
	return out, nil
}

// capGraph groups the siblings, keeps what joins a start and caps the nodes; it is how many nodes it left out.
func capGraph(d *draft, expand []string, res resolvedStart) int {
	groupArtifacts(d, expand)
	groupTurns(d, expand)
	grouped := d.nodes.size()
	pruneToStart(d)
	own := ""
	if res.itemTurn != nil {
		own = res.itemTurn.ID
	}
	capNodes(d, own)
	return grouped - d.nodes.size() + res.startsCut
}

func sortedGraph(d *draft) ([]provNode, []ProvenanceEdge) {
	nodes := d.nodes.values()
	sort.SliceStable(nodes, func(i, j int) bool { return compareProvNodes(nodes[i], nodes[j]) < 0 })
	out := make([]provNode, len(nodes))
	for i, n := range nodes {
		out[i] = *n
	}
	edges := append([]ProvenanceEdge{}, d.edges...)
	sort.SliceStable(edges, func(i, j int) bool { return collation.Compare(edges[i].ID, edges[j].ID) < 0 })
	return out, edges
}

func edgesWithEnds(d *draft) []ProvenanceEdge {
	var out []ProvenanceEdge
	for _, e := range d.edges {
		_, from := d.nodes.get(e.From)
		_, to := d.nodes.get(e.To)
		if from && to {
			out = append(out, e)
		}
	}
	return out
}

// draftOf is the draft of the graph: its nodes with their facts and the state each version has now.
func draftOf(ctx context.Context, tx db.TenantTx, env db.Environment, graph walkGraph) (*draft, []*walkStep, []stateNode, error) {
	steps := make([]*walkStep, 0, graph.steps.size())
	artifactsOf := map[int64]*stepArtifacts{}
	var lineage []lineageStep
	for _, s := range graph.steps.values() {
		steps = append(steps, s.w)
		lineage = append(lineage, s.w.step)
		a := s.w.artifacts
		artifactsOf[s.w.row.ID] = &a
	}
	d := &draft{nodes: newOrdered[*provNode](), edges: graph.edges}
	namespaces := namespacesOf(graph.steps)
	var stateNodes []stateNode
	for _, id := range graph.versions.keys {
		n := graph.versions.m[id]
		d.nodes.set(id, &provNode{art: artifactNodeOf(id, n, namespaces)})
		stateNodes = append(stateNodes, stateNode{Key: id, Kind: n.Kind, Ref: n.Ref, VersionKey: n.VersionKey, Depth: n.depth})
	}
	runOfTrace, err := loadRunOfSpans(ctx, tx, env, slicesx.Distinct(steps, func(w *walkStep) string { return w.row.TraceID }))
	if err != nil {
		return nil, nil, nil, err
	}
	superseded := supersededSteps(lineage, artifactsOf)
	for _, id := range graph.steps.keys {
		s := graph.steps.m[id]
		d.nodes.set(id, &provNode{step: stepNodeOf(s.w, s.depth, superseded, runOfTrace[s.w.row.TraceID])})
	}
	nowStates, err := statesOfNodes(ctx, tx, env, stateNodes, nil, true)
	if err != nil {
		return nil, nil, nil, err
	}
	applyNowStates(d, nowStates)
	return d, steps, stateNodes, nil
}

// statesOfNodes is the verdict of each node at the time `until` (nil: now, every write counts).
func statesOfNodes(ctx context.Context, tx db.TenantTx, env db.Environment, nodes []stateNode, until *string, liveOnly bool) (map[string]AtRead, error) {
	judged := nodes[:min(len(nodes), maxJudged)]
	refs := make([]versionRef, len(judged))
	for i, n := range judged {
		refs[i] = versionRef{Kind: n.Kind, Ref: n.Ref}
	}
	writes, err := loadWrites(ctx, tx, env, refs)
	if err != nil {
		return nil, err
	}
	var limit *int64
	if until != nil {
		if l, ok := readLimit(*until); ok {
			limit = &l
		}
	}
	return statesAt(judged, writes, limit, liveOnly), nil
}

// applyNowStates sets on each artifact node the state of its version now and the label of the version that replaced it.
func applyNowStates(d *draft, states map[string]AtRead) {
	for id, v := range states {
		n, ok := d.nodes.get(id)
		if !ok || n.art == nil {
			continue
		}
		n.art.VersionState = versionStateOf(v.Reason)
		n.art.NowVersionLabel = nil
		if v.Reason == reasonNewer {
			n.art.NowVersionLabel = v.NewerVersionLabel
		}
	}
}

// markAmbiguousStarts flags the start nodes of a start that matched several live versions.
func markAmbiguousStarts(d *draft, candidates int) {
	for _, n := range d.nodes.values() {
		if n.art != nil && n.art.Start {
			n.art.Ambiguous = &AmbiguousCandidates{Candidates: candidates}
		}
	}
}

// applyAtRead sets on each artifact node its verdict at the time the item was read.
func applyAtRead(d *draft, atRead map[string]AtRead) {
	for id, v := range atRead {
		if n, ok := d.nodes.get(id); ok && n.art != nil {
			v := v
			n.art.AtRead = &v
		}
	}
}

// consumption is a turn that read an artifact of the graph, and how its item resolved to the artifact.
type consumption struct {
	nodeID string
	turn   TurnNode
	match  string
}

// consumptionsOf are the turns that read the artifacts of the graph (forward only) and the turn that read the item.
func consumptionsOf(ctx context.Context, tx db.TenantTx, env db.Environment, graph walkGraph, direction string, res resolvedStart) ([]consumption, bool, error) {
	var out []consumption
	cut := false
	if direction == "forward" {
		read, readCut, err := readConsumers(ctx, tx, env, graph.versions)
		if err != nil {
			return nil, false, err
		}
		out, cut = read, readCut
	}
	return append(out, startConsumptions(graph.versions, res.itemTurn, res.startMatch)...), cut, nil
}

// startConsumptions are the consumptions of the turn that read an item: one per start node of the graph.
func startConsumptions(versions *ordered[*versionNode], itemTurn *TurnNode, startMatch *string) []consumption {
	if itemTurn == nil {
		return nil
	}
	match := consumptionMatchOf(startMatch)
	var out []consumption
	for _, id := range versions.keys {
		if versions.m[id].start {
			out = append(out, consumption{nodeID: id, turn: *itemTurn, match: match})
		}
	}
	return out
}

// addConsumptions adds the turns that read the artifacts of the graph, and the consumption edges to them.
func addConsumptions(d *draft, consumed []consumption, direction string) {
	for _, c := range consumed {
		from, ok := d.nodes.get(c.nodeID)
		if !ok {
			continue
		}
		depth := from.depth()
		if direction == "forward" {
			depth++
		}
		turn := c.turn
		if existing, ok := d.nodes.get(turn.ID); ok {
			depth = min(existing.depth(), depth)
		}
		turn.Depth = depth
		d.nodes.set(turn.ID, &provNode{turn: &turn})
		d.edges = append(d.edges, ProvenanceEdge{
			ID: "c:" + turn.TurnRef + ":" + c.nodeID, From: c.nodeID, To: turn.ID,
			Kind: "consumption", Match: strp(c.match),
		})
	}
}
