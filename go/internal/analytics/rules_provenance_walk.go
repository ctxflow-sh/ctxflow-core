package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The walk of the provenance graph: what one level takes from the steps it reads and the graph those edges describe.

// keyOf is the key of a version, whatever else the reference carries.
func keyOf(v versionRef) string { return versionOnly(v).itemKey() }

// pairsOfOutput are the pairs whose output is the item `key`.
func (s splitEdgeSet) pairsOfOutput(key string) []stepEdge {
	var out []stepEdge
	for _, p := range s.pairs {
		if keyOf(*p.Output) == key {
			out = append(out, p)
		}
	}
	return out
}

func anyInputIs(pairs []stepEdge, key string) bool {
	for _, p := range pairs {
		if keyOf(*p.Input) == key {
			return true
		}
	}
	return false
}

// reaches is true when the input `in` leads to the output `out`: a pair joins them, or the output has no pair at all.
func (s splitEdgeSet) reaches(in, out string) bool {
	paired := s.pairsOfOutput(out)
	return len(paired) == 0 || anyInputIs(paired, in)
}

// produced is true when some output of the step comes from the input `in`.
func (s splitEdgeSet) produced(in string) bool {
	for _, o := range s.outputs {
		if s.reaches(in, keyOf(o)) {
			return true
		}
	}
	return false
}

// endedOf is why nothing came out of an input of a step, for the `input -> step` edges of a forward walk.
func endedOf(w *walkStep, input versionRef) *string {
	s := splitEdges(w)
	switch {
	case s.produced(keyOf(input)):
		return nil
	case w.step.Failed:
		return strp("failed")
	case len(s.pairs) > 0:
		return strp("discarded")
	}
	return strp("no_output")
}

func (s splitEdgeSet) routes(from, to string) bool {
	return containsKey(s.outputs, to) && containsKey(s.inputs, from) && s.reaches(from, to)
}

// declaredRoute is true when a step of the level takes `from` as input and outputs `to` (a pair names both, or the
// output has no pair at all): a declared route that joins the same two versions hides the unobserved link of an upsert.
func declaredRoute(steps []*walkStep, from, to versionRef) bool {
	fk, tk := keyOf(from), keyOf(to)
	for _, w := range steps {
		if splitEdges(w).routes(fk, tk) {
			return true
		}
	}
	return false
}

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
		if lv.hit(o) {
			backwardFrom(w, s, o, lv)
		}
	}
}

func backwardFrom(w *walkStep, s splitEdgeSet, o versionRef, lv walkLevel) {
	lv.add(walkEdge{kind: "output", step: w, to: vp(o), link: linkKind(o), depth: lv.depth}, nil)
	paired := s.pairsOfOutput(keyOf(o))
	for _, i := range s.inputs {
		if len(paired) == 0 || anyInputIs(paired, keyOf(i)) {
			lv.add(walkEdge{kind: "input", step: w, from: vp(i), link: linkKind(i), depth: lv.depth}, vp(i))
		}
	}
	addUnobservedBackward(w, o, lv)
}

// walkForward is one step of a forward level: the inputs on the frontier, the outputs they reach and the upsert outputs of a document.
func walkForward(w *walkStep, lv walkLevel) {
	s := splitEdges(w)
	for _, i := range s.inputs {
		if lv.hit(i) {
			forwardFrom(w, s, i, lv)
		}
	}
	if !w.step.Failed {
		forwardDocuments(w, s, lv)
	}
}

func forwardFrom(w *walkStep, s splitEdgeSet, i versionRef, lv walkLevel) {
	lv.add(walkEdge{kind: "input", step: w, from: vp(i), link: linkKind(i), depth: lv.depth, ended: endedOf(w, i)}, nil)
	for _, o := range s.outputs {
		if s.reaches(keyOf(i), keyOf(o)) {
			lv.add(walkEdge{kind: "output", step: w, to: vp(o), link: linkKind(o), depth: lv.depth}, vp(o))
		}
	}
}

func forwardDocuments(w *walkStep, s splitEdgeSet, lv walkLevel) {
	for _, d := range w.artifacts.Documents {
		doc := versionOnly(d.versionRef)
		if !lv.hit(doc) {
			continue
		}
		for _, o := range s.outputs {
			if !declaredRoute(lv.steps, doc, versionOnly(o)) {
				lv.add(walkEdge{kind: "unobserved", from: &doc, to: vp(o), link: "unobserved", depth: lv.depth}, vp(o))
			}
		}
	}
}

// graphBuilder builds the graph the walk edges describe: version nodes by id, step nodes, edges, depths.
type graphBuilder struct {
	environmentID string
	open          map[string]bool
	farTo         bool
	g             walkGraph
}

func (b *graphBuilder) idOf(v versionRef) string {
	return "artifact:" + wire.StableRef(b.environmentID, v.Kind, v.Ref, v.VersionKey)
}

// fold drops the version of an artifact the walk met with an unknown version: that one stands for them all.
func (b *graphBuilder) fold(v versionRef) versionRef {
	v = versionOnly(v)
	if b.open[v.artifactKey()] {
		v.VersionKey = ""
	}
	return v
}

func (b *graphBuilder) touch(v0 versionRef, depth int, w *walkStep) string {
	v := b.fold(v0)
	id := b.idOf(v)
	if known, ok := b.g.versions.get(id); ok {
		known.depth = min(known.depth, depth)
		if known.via == nil {
			known.via = w
		}
		return id
	}
	b.g.versions.set(id, &versionNode{versionRef: v, depth: depth, via: w})
	return id
}

func (b *graphBuilder) touchStep(w *walkStep, depth int) string {
	id := "step:" + w.row.SpanRef
	if known, ok := b.g.steps.get(id); ok {
		depth = min(known.depth, depth)
	}
	b.g.steps.set(id, &stepAt{w, depth})
	return id
}

// ends are the nodes an edge joins: the near end is one level above the far end, the far end follows the direction.
func (b *graphBuilder) ends(e walkEdge, stepID string) (from, to string) {
	depthOf := func(far bool) int {
		if far {
			return e.depth
		}
		return e.depth - 1
	}
	switch e.kind {
	case "input":
		return b.touch(*e.from, depthOf(!b.farTo), e.step), stepID
	case "output":
		return stepID, b.touch(*e.to, depthOf(b.farTo), e.step)
	}
	return b.touch(*e.from, depthOf(!b.farTo), nil), b.touch(*e.to, depthOf(b.farTo), nil)
}

func (b *graphBuilder) addEdge(e walkEdge) {
	var stepID string
	if e.step != nil {
		stepID = b.touchStep(e.step, e.depth)
	}
	from, to := b.ends(e, stepID)
	pe := ProvenanceEdge{ID: e.kind[:1] + ":" + from + ">" + to, From: from, To: to, Kind: "derivation", Confidence: strp(e.link)}
	if e.kind == "input" {
		pe.Ended = e.ended
	}
	b.g.edges = append(b.g.edges, pe)
}

// addStart marks the node of a start, or adds it when the walk never met it.
func (b *graphBuilder) addStart(s versionRef) {
	sv := b.fold(s)
	hit := false
	for _, n := range b.g.versions.values() {
		if sameVersionOf(n.versionRef, sv) {
			n.start = true
			hit = true
		}
	}
	if !hit {
		b.g.versions.set(b.idOf(sv), &versionNode{versionRef: sv, start: true})
	}
}

func graphOfEdges(environmentID string, edges []walkEdge, direction string, starts []versionRef) walkGraph {
	b := &graphBuilder{
		environmentID: environmentID, open: openArtifacts(edges, starts), farTo: direction == "forward",
		g: walkGraph{versions: newOrdered[*versionNode](), steps: newOrdered[*stepAt]()},
	}
	for _, e := range edges {
		b.addEdge(e)
	}
	for _, s := range starts {
		b.addStart(s)
	}
	return b.g
}
