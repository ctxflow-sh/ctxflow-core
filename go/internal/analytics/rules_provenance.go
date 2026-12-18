package analytics

import (
	"math"
	"sort"
	"strings"
)

// The provenance graph (port of the pure half of server/analytics/provenance.repo.ts): the edges of the data walk, the
// graph they describe, the groups of siblings and the node cap. Holds no content: ids, versions, declared names,
// counts and states.

const (
	maxProvenanceNodes = 40
	groupThreshold     = 6
	maxExpandedGroup   = 100
	maxHops            = 2000
	maxHopSpans        = 2000
	maxConsumers       = 50
	maxRunStarts       = 100
	maxRunDepth        = 5
	maxChainNodes      = 200
	maxChainListed     = 10
)

// ArtifactFacts are the facts a visible name is made of; nil when unknown.
type ArtifactFacts struct {
	SourceTitle  *string `json:"sourceTitle" nullable:"true"`
	SourceID     *string `json:"sourceId" nullable:"true"`
	ChunkOrdinal *int    `json:"chunkOrdinal" nullable:"true"`
	DataSource   *string `json:"dataSource" nullable:"true"`
}

// AtRead is the verdict of one version at the read of an item.
type AtRead struct {
	State             string  `json:"state" enum:"current,stale,unknown"`
	Reason            string  `json:"reason" enum:"latest_at_read,newer_version,deleted,no_version,not_written_before_read,unclear_later_write,no_retrieval_time"`
	NewerVersionLabel *string `json:"newerVersionLabel" nullable:"true"`
	NewerAt           *string `json:"newerAt" nullable:"true"`
	NewerStepID       *string `json:"newerStepId" nullable:"true"`
}

// AmbiguousCandidates is how many candidates an ambiguous node has.
type AmbiguousCandidates struct {
	Candidates int `json:"candidates"`
}

// ArtifactNode is a version of an artifact in the graph.
type ArtifactNode struct {
	ID              string               `json:"id"`
	Type            string               `json:"type" enum:"artifact"`
	Kind            string               `json:"kind"`
	Ref             string               `json:"ref"`
	Depth           int                  `json:"depth"`
	Start           bool                 `json:"start"`
	VersionKey      *string              `json:"versionKey" nullable:"true"`
	VersionLabel    *string              `json:"versionLabel" nullable:"true"`
	VersionOrdinal  *int                 `json:"versionOrdinal" nullable:"true"`
	FirstSeenAt     *string              `json:"firstSeenAt" nullable:"true"`
	VersionState    string               `json:"versionState" enum:"current,replaced,deleted,unknown"`
	NowVersionLabel *string              `json:"nowVersionLabel" nullable:"true"`
	Namespaces      []string             `json:"namespaces"`
	Plain           *string              `json:"plain" nullable:"true" enum:"value,value_hash"`
	Ambiguous       *AmbiguousCandidates `json:"ambiguous" nullable:"true"`
	Facts           ArtifactFacts        `json:"facts"`
	AtRead          *AtRead              `json:"atRead" nullable:"true"`
}

// StepNode is a step of the graph.
type StepNode struct {
	ID          string            `json:"id"`
	Type        string            `json:"type" enum:"step"`
	Depth       int               `json:"depth"`
	Name        string            `json:"name"`
	Status      string            `json:"status" enum:"ok,failed"`
	Superseded  bool              `json:"superseded"`
	Attempt     *int              `json:"attempt" nullable:"true"`
	StartedAt   string            `json:"startedAt"`
	EndedAt     *string           `json:"endedAt" nullable:"true"`
	ServiceName *string           `json:"serviceName" nullable:"true"`
	RunRef      *string           `json:"runRef" nullable:"true"`
	TraceID     string            `json:"traceId"`
	SpanID      string            `json:"spanId"`
	Declared    map[string]string `json:"declared"`
}

// TurnNode is a turn that read an artifact of the graph.
type TurnNode struct {
	ID                    string  `json:"id"`
	Type                  string  `json:"type" enum:"turn"`
	TurnRef               string  `json:"turnRef"`
	Seq                   *int    `json:"seq" nullable:"true"`
	ConversationRef       *string `json:"conversationRef" nullable:"true"`
	ConversationTitle     *string `json:"conversationTitle" nullable:"true"`
	ConversationStartedAt *string `json:"conversationStartedAt" nullable:"true"`
	StartedAt             *string `json:"startedAt" nullable:"true"`
	Depth                 int     `json:"depth"`
}

// GroupNode hides the siblings of one step and side (or the turns of one artifact) above the threshold.
type GroupNode struct {
	ID       string         `json:"id"`
	Type     string         `json:"type" enum:"group"`
	GroupKey string         `json:"groupKey"`
	Of       string         `json:"of" enum:"artifact,turn"`
	Kind     *string        `json:"kind" nullable:"true"`
	Count    int            `json:"count"`
	States   map[string]int `json:"states"`
	Depth    int            `json:"depth"`
}

// ProvenanceEdge is an edge of the graph. It is not always acyclic.
type ProvenanceEdge struct {
	ID         string  `json:"id"`
	From       string  `json:"from"`
	To         string  `json:"to"`
	Kind       string  `json:"kind" enum:"derivation,consumption"`
	Confidence *string `json:"confidence" nullable:"true" enum:"declared,matched,unobserved"`
	Ended      *string `json:"ended" nullable:"true" enum:"failed,discarded,no_output"`
	Match      *string `json:"match" nullable:"true" enum:"version,live,ambiguous,artifact"`
}

// ChainGap is the inputs of a failed step of the runs of the chain that did not get through.
type ChainGap struct {
	StepID     string `json:"stepId"`
	Name       string `json:"name"`
	NotThrough int    `json:"notThrough"`
}

// ChainFreshness is the freshness of the chain of an item at the time it was read.
type ChainFreshness struct {
	State        string     `json:"state" enum:"current,stale,unknown"`
	Reason       string     `json:"reason" enum:"judged_current,newer_version,deleted,chain_cut,unclear,no_versions,ambiguous_item,no_retrieval_time"`
	At           *string    `json:"at" nullable:"true"`
	StaleNodeIDs []string   `json:"staleNodeIds"`
	Unjudged     int        `json:"unjudged"`
	Gaps         []ChainGap `json:"gaps"`
}

// provNode is a node of the graph: exactly one of the four is set.
type provNode struct {
	art   *ArtifactNode
	step  *StepNode
	turn  *TurnNode
	group *GroupNode
}

func (n *provNode) id() string {
	switch {
	case n.art != nil:
		return n.art.ID
	case n.step != nil:
		return n.step.ID
	case n.turn != nil:
		return n.turn.ID
	}
	return n.group.ID
}

func (n *provNode) depth() int {
	switch {
	case n.art != nil:
		return n.art.Depth
	case n.step != nil:
		return n.step.Depth
	case n.turn != nil:
		return n.turn.Depth
	}
	return n.group.Depth
}

func (n *provNode) typeOrder() int {
	switch {
	case n.art != nil:
		return 0
	case n.group != nil:
		return 1
	case n.step != nil:
		return 2
	}
	return 3
}

// sortKey is the text a node sorts by after its depth and type: time then ref.
func (n *provNode) sortKey() string {
	switch {
	case n.step != nil:
		return n.step.StartedAt + "|" + n.step.ID
	case n.turn != nil:
		return textOr(n.turn.StartedAt, "") + "|" + n.turn.TurnRef
	case n.group != nil:
		return n.group.GroupKey
	}
	return n.art.Ref + "|" + textOr(n.art.VersionKey, "") + "|" + n.art.ID
}

func compareProvNodes(a, b *provNode) int {
	if d := a.depth() - b.depth(); d != 0 {
		return d
	}
	if d := a.typeOrder() - b.typeOrder(); d != 0 {
		return d
	}
	return localeCmp(a.sortKey(), b.sortKey())
}

// punctuationOrder is the order of the ASCII punctuation in the root collation (all before digits and letters).
const punctuationOrder = "\x00 _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

func collationWeight(r rune) (class, weight int) {
	switch {
	case r >= '0' && r <= '9':
		return 1, int(r)
	case r >= 'a' && r <= 'z':
		return 2, int(r)
	case r >= 'A' && r <= 'Z':
		return 2, int(r - 'A' + 'a')
	}
	if i := strings.IndexRune(punctuationOrder, r); i >= 0 {
		return 0, i
	}
	return 3, int(r)
}

// localeCmp is an approximation of `localeCompare(b, "en")`: punctuation, then digits, then letters without regard to
// case; on a tie the lower case letter comes first.
func localeCmp(a, b string) int {
	ar, br := []rune(a), []rune(b)
	for i := 0; i < len(ar) && i < len(br); i++ {
		ca, wa := collationWeight(ar[i])
		cb, wb := collationWeight(br[i])
		if ca != cb {
			return ca - cb
		}
		if wa != wb {
			return wa - wb
		}
	}
	if len(ar) != len(br) {
		return len(ar) - len(br)
	}
	for i := range ar {
		if ar[i] != br[i] {
			if ar[i] > br[i] { // lower case first
				return -1
			}
			return 1
		}
	}
	return 0
}

// ordered keeps the insertion order of a map, as a JavaScript Map does.
type ordered[V any] struct {
	keys []string
	m    map[string]V
}

func newOrdered[V any]() *ordered[V] { return &ordered[V]{m: map[string]V{}} }

func (o *ordered[V]) get(k string) (V, bool) { v, ok := o.m[k]; return v, ok }

func (o *ordered[V]) set(k string, v V) {
	if _, ok := o.m[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.m[k] = v
}

func (o *ordered[V]) del(k string) {
	if _, ok := o.m[k]; !ok {
		return
	}
	delete(o.m, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *ordered[V]) values() []V {
	out := make([]V, len(o.keys))
	for i, k := range o.keys {
		out[i] = o.m[k]
	}
	return out
}

func (o *ordered[V]) size() int { return len(o.keys) }

// walkStep is one step of the walk: a latest span version with the artifacts it names.
type walkStep struct {
	row       stepRow
	step      lineageStep
	artifacts stepArtifacts
}

// walkEdge is an edge of the walk, with the ends as versions.
type walkEdge struct {
	kind  string // input, output, unobserved
	step  *walkStep
	from  *versionRef
	to    *versionRef
	link  string
	depth int
	ended *string
}

func versionOnly(a versionRef) versionRef {
	return versionRef{Kind: a.Kind, Ref: a.Ref, VersionKey: a.VersionKey}
}

func linkKind(a versionRef) string {
	if a.Kind == "" {
		return "matched"
	}
	return "declared"
}

// endedOf is why nothing came out of an input of a step, for the `input -> step` edges of a forward walk.
func endedOf(w *walkStep, input versionRef) *string {
	edges := stepEdges(w.step, w.artifacts)
	var pairs, outputs []stepEdge
	for _, e := range edges {
		if e.Input != nil && e.Output != nil {
			pairs = append(pairs, e)
		}
		if e.Output != nil && e.Input == nil {
			outputs = append(outputs, e)
		}
	}
	inKey := versionOnly(input).itemKey()
	for _, o := range outputs {
		key := versionOnly(*o.Output).itemKey()
		matched, anyPairOut := false, false
		for _, p := range pairs {
			if versionOnly(*p.Output).itemKey() == key {
				anyPairOut = true
				if versionOnly(*p.Input).itemKey() == inKey {
					matched = true
				}
			}
		}
		if matched || !anyPairOut {
			return nil
		}
	}
	if w.step.Failed {
		return strp("failed")
	}
	if len(pairs) > 0 {
		return strp("discarded")
	}
	return strp("no_output")
}

type splitEdgeSet struct {
	pairs   []stepEdge
	outputs []versionRef
	inputs  []versionRef
}

func splitEdges(w *walkStep) splitEdgeSet {
	var s splitEdgeSet
	for _, e := range stepEdges(w.step, w.artifacts) {
		switch {
		case e.Input != nil && e.Output != nil:
			s.pairs = append(s.pairs, e)
		case e.Output != nil:
			s.outputs = append(s.outputs, *e.Output)
		case e.Input != nil:
			s.inputs = append(s.inputs, *e.Input)
		}
	}
	return s
}

// declaredRoute is true when a step of the level takes `from` as input and outputs `to` (a pair names both, or the
// output has no pair at all): a declared route that joins the same two versions hides the unobserved link of an upsert.
func declaredRoute(steps []*walkStep, from, to versionRef) bool {
	fk, tk := from.itemKey(), to.itemKey()
	for _, w := range steps {
		s := splitEdges(w)
		if !containsKey(s.outputs, tk) || !containsKey(s.inputs, fk) {
			continue
		}
		paired, any := false, false
		for _, p := range s.pairs {
			if versionOnly(*p.Output).itemKey() == tk {
				paired = true
				if versionOnly(*p.Input).itemKey() == fk {
					any = true
				}
			}
		}
		if !paired || any {
			return true
		}
	}
	return false
}

func containsKey(list []versionRef, key string) bool {
	for _, v := range list {
		if versionOnly(v).itemKey() == key {
			return true
		}
	}
	return false
}

func sameKey(a, b versionRef) bool { return versionOnly(a).itemKey() == versionOnly(b).itemKey() }

// walkLevel is what one level of the walk shares: its steps, its depth, the edge sink and the frontier test.
type walkLevel struct {
	steps []*walkStep
	depth int
	add   func(e walkEdge, far *versionRef)
	hit   func(v versionRef) bool
}

func edgeSink(edges *[]walkEdge, seenEdge, visited map[string]bool, next *[]versionRef) func(walkEdge, *versionRef) {
	return func(e walkEdge, far *versionRef) {
		spanRef, from, to := "", "", ""
		if e.step != nil {
			spanRef = e.step.row.SpanRef
		}
		if e.from != nil {
			from = e.from.itemKey()
		}
		if e.to != nil {
			to = e.to.itemKey()
		}
		id := e.kind + "|" + spanRef + "|" + from + "|" + to
		if seenEdge[id] {
			return
		}
		seenEdge[id] = true
		*edges = append(*edges, e)
		if far != nil && !visited[far.itemKey()] {
			visited[far.itemKey()] = true
			*next = append(*next, *far)
		}
	}
}

func vp(v versionRef) *versionRef { x := versionOnly(v); return &x }

func addUnobservedBackward(w *walkStep, o versionRef, lv walkLevel) {
	if len(w.artifacts.Documents) == 0 || w.step.Failed {
		return
	}
	doc := versionOnly(w.artifacts.Documents[0].versionRef)
	if declaredRoute(lv.steps, doc, versionOnly(o)) {
		return
	}
	lv.add(walkEdge{kind: "unobserved", from: &doc, to: vp(o), link: "unobserved", depth: lv.depth}, &doc)
}

// walkBackward is one step of a backward level: the outputs on the frontier, the inputs that feed them and the upsert document.
func walkBackward(w *walkStep, lv walkLevel) {
	s := splitEdges(w)
	for _, o := range s.outputs {
		if !lv.hit(o) {
			continue
		}
		lv.add(walkEdge{kind: "output", step: w, to: vp(o), link: linkKind(o), depth: lv.depth}, nil)
		var paired []stepEdge
		for _, p := range s.pairs {
			if sameKey(*p.Output, o) {
				paired = append(paired, p)
			}
		}
		for _, i := range s.inputs {
			feeds := len(paired) == 0
			for _, p := range paired {
				if sameKey(*p.Input, i) {
					feeds = true
				}
			}
			if feeds {
				lv.add(walkEdge{kind: "input", step: w, from: vp(i), link: linkKind(i), depth: lv.depth}, vp(i))
			}
		}
		addUnobservedBackward(w, o, lv)
	}
}

// walkForward is one step of a forward level: the inputs on the frontier, the outputs they reach and the upsert outputs of a document.
func walkForward(w *walkStep, lv walkLevel) {
	s := splitEdges(w)
	for _, i := range s.inputs {
		if !lv.hit(i) {
			continue
		}
		lv.add(walkEdge{kind: "input", step: w, from: vp(i), link: linkKind(i), depth: lv.depth, ended: endedOf(w, i)}, nil)
		for _, o := range s.outputs {
			reached := false
			anyPairOut := false
			for _, p := range s.pairs {
				if sameKey(*p.Output, o) {
					anyPairOut = true
					if sameKey(*p.Input, i) {
						reached = true
					}
				}
			}
			if reached || !anyPairOut {
				lv.add(walkEdge{kind: "output", step: w, to: vp(o), link: linkKind(o), depth: lv.depth}, vp(o))
			}
		}
	}
	if w.step.Failed {
		return
	}
	for _, d := range w.artifacts.Documents {
		doc := versionOnly(d.versionRef)
		if !lv.hit(doc) {
			continue
		}
		for _, o := range s.outputs {
			if declaredRoute(lv.steps, doc, versionOnly(o)) {
				continue
			}
			lv.add(walkEdge{kind: "unobserved", from: &doc, to: vp(o), link: "unobserved", depth: lv.depth}, vp(o))
		}
	}
}

// versionNode is a version node of the walk before its facts are read.
type versionNode struct {
	versionRef
	depth int
	start bool
	// via is a step that names it, for the facts of its name.
	via *walkStep
}

// openArtifacts are the artifacts the walk met with an unknown version: that version stands for them all.
func openArtifacts(edges []walkEdge, starts []versionRef) map[string]bool {
	open := map[string]bool{}
	for _, e := range edges {
		for _, v := range []*versionRef{e.from, e.to} {
			if v != nil && v.VersionKey == "" {
				open[v.artifactKey()] = true
			}
		}
	}
	for _, s := range starts {
		if s.VersionKey == "" {
			open[s.artifactKey()] = true
		}
	}
	return open
}

type stepAt struct {
	w     *walkStep
	depth int
}

type walkGraph struct {
	versions *ordered[*versionNode]
	steps    *ordered[*stepAt]
	edges    []ProvenanceEdge
}

// graphOfEdges is the graph the walk edges describe: version nodes by id, step nodes, edges, depths.
func graphOfEdges(environmentID string, edges []walkEdge, direction string, starts []versionRef) walkGraph {
	idOf := func(v versionRef) string {
		return "artifact:" + stableRefOf(environmentID, v.Kind, v.Ref, v.VersionKey)
	}
	open := openArtifacts(edges, starts)
	fold := func(v versionRef) versionRef {
		v = versionOnly(v)
		if open[v.artifactKey()] {
			v.VersionKey = ""
		}
		return v
	}
	g := walkGraph{versions: newOrdered[*versionNode](), steps: newOrdered[*stepAt]()}
	farTo := direction == "forward"
	touch := func(v0 versionRef, depth int, w *walkStep) string {
		v := fold(v0)
		id := idOf(v)
		if known, ok := g.versions.get(id); ok {
			known.depth = min(known.depth, depth)
			if known.via == nil {
				known.via = w
			}
		} else {
			g.versions.set(id, &versionNode{versionRef: v, depth: depth, via: w})
		}
		return id
	}
	for i := range edges {
		e := &edges[i]
		var stepID string
		if e.step != nil {
			stepID = "step:" + e.step.row.SpanRef
			depth := e.depth
			if known, ok := g.steps.get(stepID); ok {
				depth = min(known.depth, e.depth)
			}
			g.steps.set(stepID, &stepAt{e.step, depth})
		}
		near := e.depth - 1
		depthOf := func(isFar bool) int {
			if isFar {
				return e.depth
			}
			return near
		}
		var from, to string
		switch e.kind {
		case "input":
			from = touch(*e.from, depthOf(!farTo), e.step)
			to = stepID
		case "output":
			from = stepID
			to = touch(*e.to, depthOf(farTo), e.step)
		default:
			from = touch(*e.from, depthOf(!farTo), nil)
			to = touch(*e.to, depthOf(farTo), nil)
		}
		pe := ProvenanceEdge{ID: e.kind[:1] + ":" + from + ">" + to, From: from, To: to, Kind: "derivation", Confidence: strp(e.link)}
		if e.kind == "input" {
			pe.Ended = e.ended
		}
		g.edges = append(g.edges, pe)
	}
	for _, s := range starts {
		sv := fold(s)
		hit := false
		for _, n := range g.versions.values() {
			if sameVersionOf(n.versionRef, sv) {
				n.start = true
				hit = true
			}
		}
		if !hit {
			g.versions.set(idOf(sv), &versionNode{versionRef: sv, start: true})
		}
	}
	return g
}

// draft is the graph as the grouping and the limits see it: nodes by id, edges, and what each may hide.
type draft struct {
	nodes    *ordered[*provNode]
	edges    []ProvenanceEdge
	expanded []expandedGroup
}

type groupHead struct {
	key  string
	of   string
	kind *string
}

type anchor struct {
	id   string
	role string // inputs or outputs
}

type expandedGroup struct {
	group    groupHead
	anchor   anchor
	edgeKind string
	shown    []*provNode
}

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
		other := e.To
		if ids[e.From] {
			other = e.To
		} else {
			other = e.From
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

// hideMembers hides the members of a group behind one `group` node: they leave the nodes, their edges to the anchor
// become one edge, and their other edges leave from the group. With expanded, the first maxExpandedGroup members stay.
func hideMembers(d *draft, g groupHead, members []*provNode, a anchor, edgeKind string, expanded bool) {
	var visible []*provNode
	for _, m := range members {
		if _, ok := d.nodes.get(m.id()); ok {
			visible = append(visible, m)
		}
	}
	if len(visible) < len(members) && len(visible) <= groupThreshold {
		return
	}
	hidden := visible
	if expanded {
		shown := visible
		if len(shown) > maxExpandedGroup {
			shown = shown[:maxExpandedGroup]
			hidden = visible[maxExpandedGroup:]
		} else {
			hidden = nil
		}
		d.expanded = append(d.expanded, expandedGroup{group: g, anchor: a, edgeKind: edgeKind, shown: shown})
	}
	if len(hidden) == 0 {
		return
	}
	ids := map[string]bool{}
	for _, m := range hidden {
		ids[m.id()] = true
	}
	id := "group:" + g.key
	known, _ := d.nodes.get(id)
	d.nodes.set(id, groupNodeOf(g, id, hidden, known))
	outputs := a.role == "outputs"
	var first *ProvenanceEdge
	for i := range d.edges {
		e := d.edges[i]
		if (outputs && e.From == a.id && ids[e.To]) || (!outputs && ids[e.From] && e.To == a.id) {
			first = &d.edges[i]
			break
		}
	}
	var firstCopy ProvenanceEdge
	if first != nil {
		firstCopy = *first
	} else {
		firstCopy = ProvenanceEdge{Kind: "derivation"}
	}
	d.edges = moveEdgesToGroup(d.edges, ids, id, a.id)
	for _, m := range hidden {
		d.nodes.del(m.id())
	}
	has := false
	for _, e := range d.edges {
		if e.ID == id+":edge" {
			has = true
		}
	}
	if !has {
		firstCopy.ID, firstCopy.Kind = id+":edge", edgeKind
		if outputs {
			firstCopy.From, firstCopy.To = a.id, id
		} else {
			firstCopy.From, firstCopy.To = id, a.id
		}
		d.edges = append(d.edges, firstCopy)
	}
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

func contains(list []string, s string) bool {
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
			if c := localeCmp(members[i].art.Ref, members[j].art.Ref); c != 0 {
				return c < 0
			}
			return localeCmp(members[i].art.ID, members[j].art.ID) < 0
		})
		kind := s.kind
		hideMembers(d, groupHead{key: key, of: "artifact", kind: &kind}, members, anchor{s.anchor, s.role}, "derivation", contains(expand, key))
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
			return localeCmp(sorted[i].turn.TurnRef, sorted[j].turn.TurnRef) < 0
		})
		hideMembers(d, groupHead{key: key, of: "turn"}, sorted, anchor{artifactID, "outputs"}, "consumption", contains(expand, key))
	}
}

// pruneToStart keeps the nodes joined to a start node by the edges that are left.
func pruneToStart(d *draft) {
	next := map[string][]string{}
	for _, e := range d.edges {
		next[e.From] = append(next[e.From], e.To)
		next[e.To] = append(next[e.To], e.From)
	}
	reached := map[string]bool{}
	var queue []string
	for _, n := range d.nodes.values() {
		if n.art != nil && n.art.Start {
			reached[n.id()] = true
			queue = append(queue, n.id())
		}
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
	for _, id := range append([]string(nil), d.nodes.keys...) {
		if !reached[id] {
			d.nodes.del(id)
		}
	}
	var kept []ProvenanceEdge
	for _, e := range d.edges {
		if reached[e.From] && reached[e.To] {
			kept = append(kept, e)
		}
	}
	d.edges = kept
}

// foldExpandedOverCap folds the members of expanded groups that do not fit back into their group (a remainder group).
func foldExpandedOverCap(d *draft) {
	if len(d.expanded) == 0 {
		return
	}
	type live struct {
		expandedGroup
	}
	var lives []live
	for _, x := range d.expanded {
		var shown []*provNode
		for _, m := range x.shown {
			if _, ok := d.nodes.get(m.id()); ok {
				shown = append(shown, m)
			}
		}
		x.shown = shown
		lives = append(lives, live{x})
	}
	uniq := newOrdered[*provNode]()
	for _, x := range lives {
		for _, m := range x.shown {
			uniq.set(m.id(), m)
		}
	}
	members := uniq.values()
	sort.SliceStable(members, func(i, j int) bool { return compareProvNodes(members[i], members[j]) < 0 })
	base := d.nodes.size() - len(members)
	room := max(0, maxProvenanceNodes-base)
	keepOf := func(room int) map[string]bool {
		keep := map[string]bool{}
		for _, m := range members[:min(room, len(members))] {
			keep[m.id()] = true
		}
		return keep
	}
	for again := true; again; {
		keep := keepOf(room)
		needed := 0
		for _, x := range lives {
			folded := false
			for _, m := range x.shown {
				if !keep[m.id()] {
					folded = true
				}
			}
			if _, has := d.nodes.get("group:" + x.group.key); folded && !has {
				needed++
			}
		}
		next := max(0, maxProvenanceNodes-base-needed)
		again = next < room
		room = next
	}
	keep := keepOf(room)
	for _, x := range lives {
		var folded []*provNode
		for _, m := range x.shown {
			if !keep[m.id()] {
				folded = append(folded, m)
			}
		}
		if len(folded) > 0 {
			hideMembers(d, x.group, folded, x.anchor, x.edgeKind, false)
		}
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

// namespacesOf are the writers (`service.name`) of each artifact among the steps of the walk.
func namespacesOf(steps *ordered[*stepAt]) map[string][]string {
	out := map[string]map[string]bool{}
	for _, s := range steps.values() {
		w := s.w
		if w.row.ServiceName == nil || w.step.Failed {
			continue
		}
		for _, list := range [][]stepArtifact{w.artifacts.Outputs, w.artifacts.Inputs} {
			for _, a := range list {
				if !contains(writers[a.Kind], w.step.kind()) {
					continue
				}
				key := a.artifactKey()
				if out[key] == nil {
					out[key] = map[string]bool{}
				}
				out[key][*w.row.ServiceName] = true
			}
		}
	}
	res := map[string][]string{}
	for k, set := range out {
		list := make([]string, 0, len(set))
		for s := range set {
			list = append(list, s)
		}
		sort.Strings(list)
		res[k] = list
	}
	return res
}

func artifactNodeOf(id string, n *versionNode, namespaces map[string][]string) *ArtifactNode {
	a := &ArtifactNode{ID: id, Type: "artifact", Kind: n.Kind, Ref: n.Ref, Depth: n.depth, Start: n.start, VersionState: "unknown",
		Namespaces: []string{}, Plain: plainOf(n.versionRef), Facts: factsOfVersion(n)}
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

func stepNodeOf(w *walkStep, depth int, superseded map[int64]bool, runOf runOfSpan) *StepNode {
	r := w.row
	var runRef *string
	if runOf != nil {
		runRef = runOf(r.SpanID)
	} else {
		runRef = r.PipelineRef
	}
	if runRef == nil && runOf != nil {
		runRef = nil
	}
	return &StepNode{ID: "step:" + r.SpanRef, Type: "step", Depth: depth, Name: r.StepName, Status: w.step.status(), Superseded: superseded[r.ID],
		Attempt: r.StepAttempt, StartedAt: textOr(r.StartedISO, ""), EndedAt: r.EndedISO, ServiceName: r.ServiceName, RunRef: runRef,
		TraceID: r.TraceID, SpanID: r.SpanID, Declared: declaredOfStep(r)}
}
