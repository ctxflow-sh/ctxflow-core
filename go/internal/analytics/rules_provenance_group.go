package analytics

import (
	"slices"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// stillVisible are the members a group has not hidden yet (an output of one step that is an input of the next is counted once).
func stillVisible(d *draft, members []*provNode) []*provNode {
	var out []*provNode
	for _, m := range members {
		if _, ok := d.nodes.get(m.id()); ok {
			out = append(out, m)
		}
	}
	return out
}

// anchorEdge is the first edge between the anchor and the members, the one the group edge copies.
func anchorEdge(d *draft, ids map[string]bool, a anchor) ProvenanceEdge {
	outputs := a.role == "outputs"
	for _, e := range d.edges {
		if (outputs && e.From == a.id && ids[e.To]) || (!outputs && ids[e.From] && e.To == a.id) {
			return e
		}
	}
	return ProvenanceEdge{Kind: "derivation"}
}

func hasEdge(edges []ProvenanceEdge, id string) bool {
	for _, e := range edges {
		if e.ID == id {
			return true
		}
	}
	return false
}

// hideMembers hides the members of a group behind one `group` node: they leave the nodes, their edges to the anchor
// become one edge, and their other edges leave from the group. With expanded, the first maxExpandedGroup members stay.
func hideMembers(d *draft, g groupHead, members []*provNode, a anchor, edgeKind string, expanded bool) {
	visible := stillVisible(d, members)
	if len(visible) < len(members) && len(visible) <= groupThreshold {
		return
	}
	hidden := visible
	if expanded {
		shown := visible[:min(len(visible), maxExpandedGroup)]
		hidden = visible[len(shown):]
		d.expanded = append(d.expanded, expandedGroup{group: g, anchor: a, edgeKind: edgeKind, shown: shown})
	}
	if len(hidden) > 0 {
		hideInto(d, g, hidden, a, edgeKind)
	}
}

func hideInto(d *draft, g groupHead, hidden []*provNode, a anchor, edgeKind string) {
	ids := map[string]bool{}
	for _, m := range hidden {
		ids[m.id()] = true
	}
	id := "group:" + g.key
	known, _ := d.nodes.get(id)
	d.nodes.set(id, groupNodeOf(g, id, hidden, known))
	edge := anchorEdge(d, ids, a)
	d.edges = moveEdgesToGroup(d.edges, ids, id, a.id)
	for _, m := range hidden {
		d.nodes.del(m.id())
	}
	if hasEdge(d.edges, id+":edge") {
		return
	}
	edge.ID, edge.Kind = id+":edge", edgeKind
	edge.From, edge.To = id, a.id
	if a.role == "outputs" {
		edge.From, edge.To = a.id, id
	}
	d.edges = append(d.edges, edge)
}

func adjacency(edges []ProvenanceEdge) map[string][]string {
	next := map[string][]string{}
	for _, e := range edges {
		next[e.From] = append(next[e.From], e.To)
		next[e.To] = append(next[e.To], e.From)
	}
	return next
}

// reachedFrom are the nodes joined to the queue by the adjacency, the queue included.
func reachedFrom(queue []string, next map[string][]string) map[string]bool {
	reached := map[string]bool{}
	for _, id := range queue {
		reached[id] = true
	}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, to := range next[at] {
			if !reached[to] {
				reached[to] = true
				queue = append(queue, to)
			}
		}
	}
	return reached
}

func (d *draft) startIDs() []string {
	var ids []string
	for _, n := range d.nodes.values() {
		if n.art != nil && n.art.Start {
			ids = append(ids, n.id())
		}
	}
	return ids
}

// keepNodes drops every node not in keep, and the edges that lose an end.
func (d *draft) keepNodes(keep map[string]bool) {
	for _, id := range append([]string(nil), d.nodes.keys...) {
		if !keep[id] {
			d.nodes.del(id)
		}
	}
	var kept []ProvenanceEdge
	for _, e := range d.edges {
		if keep[e.From] && keep[e.To] {
			kept = append(kept, e)
		}
	}
	d.edges = kept
}

// pruneToStart keeps the nodes joined to a start node by the edges that are left.
func pruneToStart(d *draft) {
	d.keepNodes(reachedFrom(d.startIDs(), adjacency(d.edges)))
}

// liveGroup is an expanded group with the members that are still nodes.
func liveGroups(d *draft) []expandedGroup {
	var lives []expandedGroup
	for _, x := range d.expanded {
		x.shown = stillVisible(d, x.shown)
		lives = append(lives, x)
	}
	return lives
}

// uniqueMembers are the members shown by all groups, once each, in node order.
func uniqueMembers(lives []expandedGroup) []*provNode {
	uniq := newOrdered[*provNode]()
	for _, x := range lives {
		for _, m := range x.shown {
			uniq.set(m.id(), m)
		}
	}
	members := uniq.values()
	sort.SliceStable(members, func(i, j int) bool { return compareProvNodes(members[i], members[j]) < 0 })
	return members
}

func keepFirst(members []*provNode, room int) map[string]bool {
	keep := map[string]bool{}
	for _, m := range members[:min(room, len(members))] {
		keep[m.id()] = true
	}
	return keep
}

func foldedOf(x expandedGroup, keep map[string]bool) []*provNode {
	var folded []*provNode
	for _, m := range x.shown {
		if !keep[m.id()] {
			folded = append(folded, m)
		}
	}
	return folded
}

// remainderNodes is how many groups need a remainder node of their own to hold the members folded back.
func remainderNodes(d *draft, lives []expandedGroup, keep map[string]bool) int {
	needed := 0
	for _, x := range lives {
		if _, has := d.nodes.get("group:" + x.group.key); !has && len(foldedOf(x, keep)) > 0 {
			needed++
		}
	}
	return needed
}

// memberRoom is the room the cap leaves for members: a group with no remainder node needs one more node when some of
// its members are folded.
func memberRoom(d *draft, lives []expandedGroup, members []*provNode) int {
	base := d.nodes.size() - len(members)
	room := max(0, maxProvenanceNodes-base)
	for {
		needed := remainderNodes(d, lives, keepFirst(members, room))
		next := max(0, maxProvenanceNodes-base-needed)
		if next >= room {
			return room
		}
		room = next
	}
}

// foldExpandedOverCap folds the members of expanded groups that do not fit back into their group (a remainder group).
func foldExpandedOverCap(d *draft) {
	if len(d.expanded) == 0 {
		return
	}
	lives := liveGroups(d)
	members := uniqueMembers(lives)
	keep := keepFirst(members, memberRoom(d, lives, members))
	for _, x := range lives {
		if folded := foldedOf(x, keep); len(folded) > 0 {
			hideMembers(d, x.group, folded, x.anchor, x.edgeKind, false)
		}
	}
}

// namespaceWriter is the service that wrote the artifacts of a step (the artifacts it names, only for the kinds it writes).
func addNamespaces(out map[string]map[string]bool, w *walkStep) {
	if w.row.ServiceName == nil || w.step.Failed {
		return
	}
	for _, list := range [][]stepArtifact{w.artifacts.Outputs, w.artifacts.Inputs} {
		for _, a := range list {
			if !slices.Contains(writers[a.Kind], w.step.kind()) {
				continue
			}
			if out[a.artifactKey()] == nil {
				out[a.artifactKey()] = map[string]bool{}
			}
			out[a.artifactKey()][*w.row.ServiceName] = true
		}
	}
}

// namespacesOf are the writers (`service.name`) of each artifact among the steps of the walk.
func namespacesOf(steps *ordered[*stepAt]) map[string][]string {
	sets := map[string]map[string]bool{}
	for _, s := range steps.values() {
		addNamespaces(sets, s.w)
	}
	res := map[string][]string{}
	for k, set := range sets {
		list := make([]string, 0, len(set))
		for s := range set {
			list = append(list, s)
		}
		sort.Strings(list)
		res[k] = list
	}
	return res
}

// declaredFacts are the facts a step declares about itself.
func declaredFacts(r stepRow) map[string]string {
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

// stepNodeOf is the node of a step: its run is the one its trace gives it, else its own mark.
func stepNodeOf(w *walkStep, depth int, superseded map[int64]bool, runOf runOfSpan) *StepNode {
	r := w.row
	var runRef *string
	if runOf != nil {
		runRef = runOf(r.SpanID)
	}
	if runRef == nil {
		runRef = r.PipelineRef
	}
	return &StepNode{
		ID: "step:" + r.SpanRef, Type: "step", Depth: depth, Name: r.StepName, Status: w.step.status(), Superseded: superseded[r.ID],
		Attempt: r.StepAttempt, StartedAt: textOr(r.StartedISO, ""), EndedAt: r.EndedISO, ServiceName: r.ServiceName, RunRef: runRef,
		TraceID: r.TraceID, SpanID: r.SpanID, Declared: declaredFacts(r),
	}
}
