package analytics

import (
	"math"
	"sort"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
)

func (d *draft) artifactOf(id string) *ArtifactNode {
	if n, ok := d.nodes.get(id); ok {
		return n.art
	}
	return nil
}

// moveEdgesToGroup are the edges after a group hides ids: an edge of a member to the anchor or to another member is
// dropped; any other edge of a member now ends at the group, one per other end and kind.
func moveEdgesToGroup(edges []ProvenanceEdge, ids map[string]bool, groupID, anchorID string) []ProvenanceEdge {
	at := func(id string) string {
		if ids[id] {
			return groupID
		}
		return id
	}
	var out []ProvenanceEdge
	moved := newOrdered[ProvenanceEdge]()
	for _, e := range edges {
		if !ids[e.From] && !ids[e.To] {
			out = append(out, e)
			continue
		}
		other := e.From
		if ids[e.From] {
			other = e.To
		}
		if other == anchorID || ids[other] {
			continue
		}
		edge := e
		edge.From, edge.To = at(e.From), at(e.To)
		key := edge.From + "|" + edge.To + "|" + edge.Kind
		if _, ok := moved.get(key); !ok {
			moved.set(key, edge)
		}
	}
	return append(out, moved.values()...)
}

func groupNodeOf(g groupHead, id string, hidden []*provNode, known *provNode) *provNode {
	var before *GroupNode
	if known != nil {
		before = known.group
	}
	states := map[string]int{}
	count := len(hidden)
	depth := math.MaxInt
	if before != nil {
		for k, v := range before.States {
			states[k] = v
		}
		count += before.Count
		depth = before.Depth
	}
	for _, m := range hidden {
		if m.art != nil {
			states[m.art.VersionState]++
		}
		depth = min(depth, m.depth())
	}
	return &provNode{group: &GroupNode{ID: id, Type: "group", GroupKey: g.key, Of: g.of, Kind: g.kind, Count: count, States: states, Depth: depth}}
}

type sibling struct {
	key    string
	anchor string
	role   string
	member *provNode
}

// siblingOf is the artifact an edge puts on one side of a step, with the group it belongs to.
func siblingOf(d *draft, e ProvenanceEdge) *sibling {
	if e.Kind != "derivation" {
		return nil
	}
	if from := d.artifactOf(e.From); from != nil && !from.Start && strings.HasPrefix(e.To, "step:") {
		n, _ := d.nodes.get(e.From)
		return &sibling{key: e.To + "|in|" + from.Kind, anchor: e.To, role: "inputs", member: n}
	}
	if to := d.artifactOf(e.To); to != nil && !to.Start && strings.HasPrefix(e.From, "step:") {
		n, _ := d.nodes.get(e.To)
		return &sibling{key: e.From + "|out|" + to.Kind, anchor: e.From, role: "outputs", member: n}
	}
	return nil
}

func hasString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// groupArtifacts: artifacts of one kind on one side of a step above the threshold become a group; a start is never hidden.
func groupArtifacts(d *draft, expand []string) {
	type side struct {
		anchor, role, kind string
		members            *ordered[*provNode]
	}
	sides := newOrdered[*side]()
	for _, e := range d.edges {
		sb := siblingOf(d, e)
		if sb == nil {
			continue
		}
		s, ok := sides.get(sb.key)
		if !ok {
			s = &side{anchor: sb.anchor, role: sb.role, kind: sb.member.art.Kind, members: newOrdered[*provNode]()}
			sides.set(sb.key, s)
		}
		s.members.set(sb.member.id(), sb.member)
	}
	for _, key := range sides.keys {
		s := sides.m[key]
		if s.members.size() <= groupThreshold {
			continue
		}
		members := s.members.values()
		sort.SliceStable(members, func(i, j int) bool {
			if c := collation.Compare(members[i].art.Ref, members[j].art.Ref); c != 0 {
				return c < 0
			}
			return collation.Compare(members[i].art.ID, members[j].art.ID) < 0
		})
		kind := s.kind
		hideMembers(d, groupHead{key: key, of: "artifact", kind: &kind}, members, anchor{s.anchor, s.role}, "derivation", hasString(expand, key))
	}
}

// groupTurns: the turns that read one artifact above the threshold become a group, newest first.
func groupTurns(d *draft, expand []string) {
	readers := newOrdered[[]*provNode]()
	for _, e := range d.edges {
		n, ok := d.nodes.get(e.To)
		if e.Kind == "consumption" && ok && n.turn != nil {
			list, _ := readers.get(e.From)
			readers.set(e.From, append(list, n))
		}
	}
	for _, artifactID := range readers.keys {
		turns := readers.m[artifactID]
		if len(turns) <= groupThreshold {
			continue
		}
		key := "turns|" + artifactID
		sorted := append([]*provNode(nil), turns...)
		sort.SliceStable(sorted, func(i, j int) bool {
			a, b := textOr(sorted[i].turn.StartedAt, ""), textOr(sorted[j].turn.StartedAt, "")
			if a != b {
				return a > b
			}
			return collation.Compare(sorted[i].turn.TurnRef, sorted[j].turn.TurnRef) < 0
		})
		hideMembers(d, groupHead{key: key, of: "turn"}, sorted, anchor{artifactID, "outputs"}, "consumption", hasString(expand, key))
	}
}

// capNodes keeps at most maxProvenanceNodes nodes: the structure nearest to the start first, then the turns that read
// it. The turn of the item the graph starts from (own) is never cut.
func capNodes(d *draft, own string) {
	foldExpandedOverCap(d)
	rank := func(n *provNode) int {
		if n.id() == own {
			return 0
		}
		if n.turn != nil {
			return 2
		}
		return 1
	}
	all := d.nodes.values()
	sort.SliceStable(all, func(i, j int) bool {
		if ri, rj := rank(all[i]), rank(all[j]); ri != rj {
			return ri < rj
		}
		return compareProvNodes(all[i], all[j]) < 0
	})
	kept := map[string]bool{}
	for _, n := range all[:min(len(all), maxProvenanceNodes)] {
		kept[n.id()] = true
	}
	for _, id := range append([]string(nil), d.nodes.keys...) {
		if !kept[id] {
			d.nodes.del(id)
		}
	}
	var edges []ProvenanceEdge
	for _, e := range d.edges {
		if kept[e.From] && kept[e.To] {
			edges = append(edges, e)
		}
	}
	d.edges = edges
	pruneToStart(d)
}

// writers are the step kinds that write each kind of artifact: only those give it a namespace.
var writers = map[string][]string{"chunk": {"upsert", "delete"}, "document": {"parse"}, "record": {"data-write"}}

func plainOf(n versionRef) *string {
	if n.Kind != "" {
		return nil
	}
	if n.VersionKey == "h:"+n.Ref {
		return strp("value_hash")
	}
	return strp("value")
}

// factsOfVersion is what a visible name is made of, from the step that names the artifact.
func factsOfVersion(n *versionNode) ArtifactFacts {
	via := n.via
	if n.Kind == "document" || n.Kind == "record" {
		return ArtifactFacts{SourceID: strp(n.Ref)}
	}
	if n.Kind != "chunk" || via == nil {
		return ArtifactFacts{}
	}
	var place *stepArtifact
	for _, list := range [][]stepArtifact{via.artifacts.Outputs, via.artifacts.Inputs} {
		for i := range list {
			if place == nil && list[i].Kind == n.Kind && list[i].Ref == n.Ref {
				place = &list[i]
			}
		}
	}
	f := ArtifactFacts{SourceID: via.row.StepSourceID}
	if via.step.kind() == "chunk" && place != nil {
		o := place.Position + 1
		f.ChunkOrdinal = &o
	}
	return f
}

func artifactNodeOf(id string, n *versionNode, namespaces map[string][]string) *ArtifactNode {
	a := &ArtifactNode{
		ID: id, Type: "artifact", Kind: n.Kind, Ref: n.Ref, Depth: n.depth, Start: n.start, VersionState: "unknown",
		Namespaces: []string{}, Plain: plainOf(n.versionRef), Facts: factsOfVersion(n),
	}
	if ns, ok := namespaces[n.artifactKey()]; ok {
		a.Namespaces = ns
	}
	if n.VersionKey != "" {
		a.VersionKey = strp(n.VersionKey)
		if strings.HasPrefix(n.VersionKey, "v:") {
			a.VersionLabel = strp(n.VersionKey[2:])
		}
	}
	return a
}
