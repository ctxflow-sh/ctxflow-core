package analytics

import (
	"sort"
	"strings"
)

// The lineage of the steps of a pipeline: a step is the
// latest version of a span that names inputs or outputs, an edge is a pair (input, output) of one step, a version is
// (kind, ref, versionKey). The functions work on the steps of one run (or of the few runs of a page).

const keySep = "\x00"

// versionKeyOf is `v:<label>` when the span gave a label, else `h:<hash>`, else "" (a version that cannot be told
// apart: it stands for every version of the artifact).
func versionKeyOf(label, hash *string) string {
	if label != nil {
		return "v:" + *label
	}
	if hash == nil {
		return ""
	}
	return "h:" + *hash
}

// versionRef is an artifact version a step names.
type versionRef struct {
	Kind         string
	Ref          string
	VersionKey   string
	VersionLabel *string
}

func (v versionRef) artifactKey() string { return v.Kind + keySep + v.Ref }
func (v versionRef) itemKey() string     { return v.artifactKey() + keySep + v.VersionKey }

// sameVersionOf is true when the two versions can be the same: the same artifact and a version both name, or one that
// is unknown.
func sameVersionOf(a, b versionRef) bool {
	return a.Kind == b.Kind && a.Ref == b.Ref && (a.VersionKey == "" || b.VersionKey == "" || a.VersionKey == b.VersionKey)
}

// stepArtifact is a named artifact of a step: its place in the list the span declared and its version.
type stepArtifact struct {
	versionRef
	Position int
}

type artifactPair struct{ Input, Output int }

// stepArtifacts is what a step span declares: the lists and the derivation.
type stepArtifacts struct {
	Inputs, Outputs []stepArtifact
	// Documents is the document an `ingest.upsert` names by its declared source keys.
	Documents []stepArtifact
	// Pairs are explicit pairs, as positions of Inputs and Outputs.
	Pairs []artifactPair
}

// lineageStep is the columns of a step that the lineage rules read (a latest span version).
type lineageStep struct {
	// RowID is `span.id` of the latest version: the key of its child rows.
	RowID   int64
	TraceID string
	SpanID  string
	Name    string
	// StepName is `step_name`, else the span name.
	StepName string
	Failed   bool
	Attempt  *int
	// StartedAt and EndedAt are fixed-width UTC texts: they compare as times.
	StartedAt   *string
	EndedAt     *string
	Derivation  *string
	Kind        *string
	PipelineRef *string
}

func (s lineageStep) status() string {
	if s.Failed {
		return "failed"
	}
	return "ok"
}

func (s lineageStep) kind() string {
	if s.Kind == nil {
		return ""
	}
	return *s.Kind
}

// writerKinds: `ingest.*` and `data.write` steps declare what they wrote, so a failed one gives no outputs.
var writerKinds = map[string]bool{"parse": true, "chunk": true, "embed": true, "upsert": true, "delete": true, "data-write": true}

// stepEdge is one edge of a step: `input -> step`, `step -> output` or a pair.
type stepEdge struct {
	Input, Output *versionRef
	// Link is `declared`, or `matched` when a side is a plain value.
	Link string
}

func linkOf(input, output *versionRef) string {
	if (input != nil && input.Kind == "") || (output != nil && output.Kind == "") {
		return "matched"
	}
	return "declared"
}

type artifactLink struct{ input, output stepArtifact }

func findArtifact(list []stepArtifact, pos int) *stepArtifact {
	for i := range list {
		if list[i].Position == pos {
			return &list[i]
		}
	}
	return nil
}

func pairsByPosition(a stepArtifacts, outputs []stepArtifact) []artifactLink {
	var pairs []artifactLink
	for _, o := range outputs {
		if in := findArtifact(a.Inputs, o.Position); in != nil {
			pairs = append(pairs, artifactLink{*in, o})
		}
	}
	return pairs
}

func pairsExplicit(a stepArtifacts, outputs []stepArtifact) []artifactLink {
	var pairs []artifactLink
	for _, p := range a.Pairs {
		in, out := findArtifact(a.Inputs, p.Input), findArtifact(outputs, p.Output)
		if in != nil && out != nil {
			pairs = append(pairs, artifactLink{*in, *out})
		}
	}
	return pairs
}

// derivedPairs are the (input, output) pairs a step derives, by position (`pairs`) or as declared (`explicit`).
func derivedPairs(step lineageStep, a stepArtifacts, outputs []stepArtifact) []artifactLink {
	if step.Derivation == nil {
		return nil
	}
	switch *step.Derivation {
	case "pairs":
		return pairsByPosition(a, outputs)
	case "explicit":
		return pairsExplicit(a, outputs)
	}
	return nil
}

// stepEdges are the edges of one step: always `input -> step` and `step -> output`, plus a pair when the step derives
// by pairs or explicitly. A failed writer keeps its inputs and drops its outputs and pairs.
func stepEdges(step lineageStep, a stepArtifacts) []stepEdge {
	outputs := a.Outputs
	if step.Failed && writerKinds[step.kind()] {
		outputs = nil
	}
	var pairs []artifactLink
	if outputs != nil {
		pairs = derivedPairs(step, a, outputs)
	}
	var out []stepEdge
	for _, in := range a.Inputs {
		v := in.versionRef
		out = append(out, stepEdge{Input: &v, Link: linkOf(&v, nil)})
	}
	for _, o := range outputs {
		v := o.versionRef
		out = append(out, stepEdge{Output: &v, Link: linkOf(nil, &v)})
	}
	for _, p := range pairs {
		i, o := p.input.versionRef, p.output.versionRef
		out = append(out, stepEdge{Input: &i, Output: &o, Link: linkOf(&i, &o)})
	}
	return out
}

// inputSet is the inputs of a step as a sorted set of version identities, for the retry rule.
func inputSet(a *stepArtifacts) string {
	if a == nil {
		return ""
	}
	seen := map[string]bool{}
	var keys []string
	for _, i := range a.Inputs {
		k := i.itemKey()
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}

// laterAttempt is true when later is a later attempt of step: a greater attempt, or both without one and a later start.
func laterAttempt(step, later lineageStep) bool {
	if step.Attempt != nil {
		return later.Attempt != nil && *later.Attempt > *step.Attempt
	}
	return later.Attempt == nil && step.StartedAt != nil && later.StartedAt != nil && *later.StartedAt > *step.StartedAt
}

func artifactsOfRow(m map[int64]*stepArtifacts, id int64) *stepArtifacts { return m[id] }

// nameKey is the pipeline and step name that the attempts of a step share.
func nameKey(s lineageStep) string { return refText(s.PipelineRef) + keySep + s.StepName }

// attemptsOfFailed are the steps of the pipeline and name of each failed step, by that key: the only ones the retry and
// omission rules compare with it. A step of no pipeline is in none.
func attemptsOfFailed(steps []lineageStep) map[string][]lineageStep {
	out := map[string][]lineageStep{}
	for _, s := range steps {
		if s.Failed && s.PipelineRef != nil {
			out[nameKey(s)] = nil
		}
	}
	if len(out) == 0 {
		return out
	}
	for _, s := range steps {
		if s.PipelineRef == nil {
			continue
		}
		if group, ok := out[nameKey(s)]; ok {
			out[nameKey(s)] = append(group, s)
		}
	}
	return out
}

// supersededSteps are the failed steps that a later attempt took over: same pipeline and step name, the same set of
// input versions, and a later attempt.
func supersededSteps(steps []lineageStep, artifacts map[int64]*stepArtifacts) map[int64]bool {
	out := map[int64]bool{}
	sets := map[int64]string{}
	setOf := func(id int64) string {
		set, done := sets[id]
		if !done {
			set = inputSet(artifactsOfRow(artifacts, id))
			sets[id] = set
		}
		return set
	}
	attempts := attemptsOfFailed(steps)
	for _, step := range steps {
		if !step.Failed || step.PipelineRef == nil {
			continue
		}
		for _, other := range attempts[nameKey(step)] {
			if other.RowID != step.RowID && laterAttempt(step, other) && setOf(other.RowID) == setOf(step.RowID) {
				out[step.RowID] = true
				break
			}
		}
	}
	return out
}

func refText(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// candidatesOf are the steps whose artifacts the retry and omission rules need: each failed step and the steps of its
// name in its run.
func candidatesOf(steps []lineageStep) []int64 {
	failed := map[string]bool{}
	for _, s := range steps {
		if s.Failed {
			failed[refText(s.PipelineRef)+keySep+s.StepName] = true
		}
	}
	var ids []int64
	for _, s := range steps {
		if failed[refText(s.PipelineRef)+keySep+s.StepName] {
			ids = append(ids, s.RowID)
		}
	}
	return ids
}

// notThrough is an input of a failed step that no later attempt took: the artifact and its version.
type notThrough = versionRef

func pairedInputs(f lineageStep, a *stepArtifacts) map[string]bool {
	paired := map[string]bool{}
	for _, e := range stepEdges(f, *a) {
		if e.Input != nil && e.Output != nil {
			paired[e.Input.itemKey()] = true
		}
	}
	return paired
}

func laterOkStep(f, s lineageStep) bool {
	return !s.Failed && s.StepName == f.StepName && f.PipelineRef != nil && s.PipelineRef != nil &&
		*s.PipelineRef == *f.PipelineRef && s.StartedAt != nil && f.StartedAt != nil && *s.StartedAt > *f.StartedAt
}

// takenInputs are the inputs that a later `ok` step of the same name and pipeline took.
func takenInputs(f lineageStep, steps []lineageStep, artifacts map[int64]*stepArtifacts) map[string]bool {
	taken := map[string]bool{}
	for _, s := range steps {
		if !laterOkStep(f, s) {
			continue
		}
		if sa := artifacts[s.RowID]; sa != nil {
			for _, i := range sa.Inputs {
				taken[i.itemKey()] = true
			}
		}
	}
	return taken
}

func missingInputs(a *stepArtifacts, paired, taken map[string]bool) []notThrough {
	seen := map[string]bool{}
	var found []notThrough
	for _, in := range a.Inputs {
		key := in.itemKey()
		if paired[key] || taken[key] || seen[key] {
			continue
		}
		seen[key] = true
		found = append(found, in.versionRef)
	}
	return found
}

// notThroughOf are the inputs each failed step (not taken over by a retry) did not get through, by step row id: an
// input with no pair that derives an output from it, which no later `ok` step of the same name and pipeline took.
func notThroughOf(steps []lineageStep, artifacts map[int64]*stepArtifacts, superseded map[int64]bool) map[int64][]notThrough {
	out := map[int64][]notThrough{}
	attempts := attemptsOfFailed(steps)
	for _, f := range steps {
		a := artifacts[f.RowID]
		if !f.Failed || superseded[f.RowID] || a == nil {
			continue
		}
		if found := missingInputs(a, pairedInputs(f, a), takenInputs(f, attempts[nameKey(f)], artifacts)); len(found) > 0 {
			out[f.RowID] = found
		}
	}
	return out
}

// artifactCount is a number of artifacts of one kind on one side of a step; Kind is "" for plain values.
type artifactCount struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

func countKinds(kinds []string) []artifactCount {
	by := map[string]int{}
	for _, k := range kinds {
		by[k]++
	}
	out := make([]artifactCount, 0, len(by))
	for k, n := range by {
		out = append(out, artifactCount{k, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

func artifactKindsOf(list []stepArtifact) []string {
	ks := make([]string, len(list))
	for i, x := range list {
		ks[i] = x.Kind
	}
	return ks
}

// discardedInputs are the inputs dropped by a derivation: only when the step derives every output from some input and
// some input has no output.
func discardedInputs(step lineageStep, a *stepArtifacts, outs []stepArtifact) int {
	paired, covered := map[string]bool{}, map[string]bool{}
	npairs := 0
	for _, e := range stepEdges(step, *a) {
		if e.Input != nil && e.Output != nil {
			npairs++
			paired[e.Input.itemKey()] = true
			covered[e.Output.itemKey()] = true
		}
	}
	if npairs == 0 {
		return 0
	}
	for _, o := range outs {
		if !covered[o.itemKey()] {
			return 0
		}
	}
	drop := map[string]bool{}
	for _, i := range a.Inputs {
		if !paired[i.itemKey()] {
			drop[i.itemKey()] = true
		}
	}
	return len(drop)
}

// edgeFacts are the counts of artifacts by kind on each side of a step, and the inputs it dropped by an explicit
// derivation.
func edgeFacts(step lineageStep, a *stepArtifacts) (inputs, outputs []artifactCount, discarded int) {
	if a == nil {
		return []artifactCount{}, []artifactCount{}, 0
	}
	outs := a.Outputs
	if step.Failed && writerKinds[step.kind()] {
		outs = nil
	}
	return countKinds(artifactKindsOf(a.Inputs)), countKinds(artifactKindsOf(outs)), discardedInputs(step, a, outs)
}
