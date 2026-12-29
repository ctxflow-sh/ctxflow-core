package projection

import (
	"math"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// What a generic step span (`ctxflow.step.name`) takes and gives. Pure: the parallel `ctxflow.step.*` lists in, the
// artifacts and their derivation out. Position i of every list of a side describes the same artifact; the length of
// `*_ids` decides, a list of another length is left out (ignored). A malformed derivation (counts of another length
// than the outputs, a sum that is not the length of `output_derived_from`, an index outside the inputs) is left out
// whole: no pair rows.

// stepIO is what the wire of a generic step gives.
type stepIO struct {
	inputs     []artifactRef
	outputs    []artifactRef
	derivation string
	pairs      []artifactPair
	// ignored are the keys of the lists left out, in reading order.
	ignored []string
}

type artifactPair struct {
	input, output artifactRef
}

// stringList is a string list as it came; a member that is not a string counts as "". ok is false when the key is
// absent or not a list.
func stringList(a *Attributes, key string) ([]string, bool) {
	list, ok := jsonList(a, key)
	if !ok {
		return nil, false
	}
	out := make([]string, len(list))
	for i, v := range list {
		out[i], _ = v.(string)
	}
	return out, true
}

// intItem is a member of an int list: a safe integer, or nothing.
type intItem struct {
	value int
	ok    bool
}

// intList is an int list as it came (an int arrives as decimal text, a whole double as a number); a member that is no
// safe integer has no value. ok is false when the key is absent or not a list.
func intList(a *Attributes, key string) ([]intItem, bool) {
	list, ok := jsonList(a, key)
	if !ok {
		return nil, false
	}
	out := make([]intItem, len(list))
	for i, v := range list {
		n, isNumber := v.(float64)
		if s, isText := v.(string); isText && intTextRe.MatchString(s) {
			n, isNumber = jsNumber(s), true
		}
		if isNumber && jsnum.IsSafeInteger(n) {
			out[i] = intItem{value: int(n), ok: true}
		}
	}
	return out, true
}

type sideKeys struct{ ids, kinds, hashes, basis string }

var (
	inputKeys  = sideKeys{semconv.StepInputIDs, semconv.StepInputKinds, semconv.StepInputHashes, semconv.StepInputBasis}
	outputKeys = sideKeys{semconv.StepOutputIDs, semconv.StepOutputKinds, semconv.StepOutputHashes, semconv.StepOutputBasis}
)

// refAt is the artifact at one position, by basis; nil when it has no id.
func refAt(id, kind, hash, declaredBasis string) *artifactRef {
	if id == "" {
		return nil
	}
	basis := declaredBasis
	switch basis {
	case semconv.ArtifactBasisDeclared, semconv.ArtifactBasisValue, semconv.ArtifactBasisValueHash:
	default:
		basis = semconv.ArtifactBasisDeclared
		if kind == "" {
			basis = semconv.ArtifactBasisValue
		}
	}
	switch {
	case basis == semconv.ArtifactBasisValueHash:
		return &artifactRef{Ref: id, Hash: &id, Slot: -1}
	case basis == semconv.ArtifactBasisDeclared && kind != "":
		ref := &artifactRef{Kind: kind, Ref: id, Slot: -1}
		if hash != "" {
			ref.Hash = &hash
		}
		return ref
	}
	return &artifactRef{Ref: id, Slot: -1}
}

// readSide is one side of a step: a slot per id (nil for an empty id, so positions keep their meaning).
func readSide(a *Attributes, keys sideKeys, ignored *[]string) []*artifactRef {
	ids, _ := stringList(a, keys.ids)
	parallel := func(key string) []string {
		list, ok := stringList(a, key)
		if ok && len(list) != len(ids) {
			*ignored = append(*ignored, key)
			return nil
		}
		return list
	}
	kinds := parallel(keys.kinds)
	hashes := parallel(keys.hashes)
	basis := parallel(keys.basis)
	at := func(list []string, i int) string {
		if i < len(list) {
			return list[i]
		}
		return ""
	}
	slots := make([]*artifactRef, len(ids))
	for i, id := range ids {
		if ref := refAt(id, at(kinds, i), at(hashes, i), at(basis, i)); ref != nil {
			ref.Slot = i
			slots[i] = ref
		}
	}
	return slots
}

// withinRange is the list when every member is an integer in [0, limit) (limit is exclusive; a count may be any
// size); ok is false otherwise.
func withinRange(list []intItem, present bool, limit float64) ([]int, bool) {
	if !present {
		return nil, false
	}
	out := make([]int, 0, len(list))
	for _, n := range list {
		if !n.ok || n.value < 0 || float64(n.value) >= limit {
			return nil, false
		}
		out = append(out, n.value)
	}
	return out, true
}

func named(slots []*artifactRef) []artifactRef {
	var out []artifactRef
	for _, r := range slots {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out
}

// readStepIO reads the inputs, outputs and derivation of a generic step span.
func readStepIO(a *Attributes) stepIO {
	var ignored []string
	inputs := readSide(a, inputKeys, &ignored)
	outputs := readSide(a, outputKeys, &ignored)
	counts, hasCounts := intList(a, semconv.StepOutputDerivedCounts)
	from, hasFrom := intList(a, semconv.StepOutputDerivedFrom)
	io := stepIO{inputs: named(inputs), outputs: named(outputs), derivation: "all"}
	if !hasCounts && !hasFrom {
		io.ignored = ignored
		return io
	}
	sizes, okSizes := withinRange(counts, hasCounts, math.Inf(1))
	sources, okSources := withinRange(from, hasFrom, float64(len(inputs)))
	total := 0.0
	for _, n := range sizes {
		total += float64(n)
	}
	if !okSizes || !okSources || len(sizes) != len(outputs) || total != float64(len(sources)) {
		io.ignored = append(ignored, semconv.StepOutputDerivedCounts, semconv.StepOutputDerivedFrom)
		return io
	}
	next := 0
	for i, count := range sizes {
		for _, index := range sources[next : next+count] {
			if inputs[index] != nil && outputs[i] != nil {
				io.pairs = append(io.pairs, artifactPair{input: *inputs[index], output: *outputs[i]})
			}
		}
		next += count
	}
	if len(io.pairs) > 0 {
		io.derivation = "explicit"
	}
	io.ignored = ignored
	return io
}
