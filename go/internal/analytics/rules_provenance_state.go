package analytics

import (
	"sort"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
)

// The state of a version of an artifact at a time, from the writes the spans declare (no state table). A write is an
// output of a span that names artifacts (a step or an ingest span), at the end of the span, else its start; a delete
// is an input of a delete span. Outputs of a failed span are not writes.
//
// With W the writes at or before the time t (the whole millisecond counts) and last the last write of the version:
//
//	no version                                              unknown  no_version
//	no write of the version in W                            unknown  not_written_before_read
//	a delete at or after last                               stale    deleted
//	a write after last of another comparable version        stale    newer_version
//	another write at or after last that is not comparable
//	  or a comparable one at the same instant               unknown  unclear_later_write
//	otherwise                                               current  latest_at_read
//
// Comparable: both labels (v:) or both hashes (h:).

const (
	maxJudged      = 500
	reasonNoRead   = "no_retrieval_time"
	stateUnknown   = "unknown"
	stateCurrent   = "current"
	stateStale     = "stale"
	reasonLatest   = "latest_at_read"
	reasonNewer    = "newer_version"
	reasonDeleted  = "deleted"
	reasonNoVer    = "no_version"
	reasonNotYet   = "not_written_before_read"
	reasonUnclear  = "unclear_later_write"
	versionPrefix  = "v:"
	artifactPrefix = "artifact:"
)

// stateNode is a version to judge: the artifact, the version key ("" for none) and its distance from the start.
type stateNode struct {
	Key, Kind, Ref, VersionKey string
	Depth                      int
}

// writeEvent is a write or a delete of an artifact.
type writeEvent struct {
	IsDelete    bool
	At          int64 // microseconds since the epoch
	ISO         string
	Seq         int
	VersionKey  string
	StepSpanRef string
	StepKind    string
	Service     string
}

// stateWriters are the span kinds whose writes make a version live now: the index write, the parse, the data write.
var stateWriters = map[string]string{"chunk": "upsert", "document": "parse", "record": "data-write"}

func noVerdict(state, reason string) AtRead { return AtRead{State: state, Reason: reason} }

func sortedByTime(ws []writeEvent) []writeEvent {
	out := append([]writeEvent(nil), ws...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

// comparableKeys is true for two labels or two hashes.
func comparableKeys(a, b string) bool {
	return len(a) >= 2 && len(b) >= 2 && a[:2] == b[:2]
}

func sameVersionWrites(all []writeEvent, key string) []writeEvent {
	var out []writeEvent
	for _, w := range all {
		if !w.IsDelete && w.VersionKey == key {
			out = append(out, w)
		}
	}
	return out
}

// ofWritersOf are the writes of the writers that wrote the version: a chunk lives in the index of its writer.
func ofWritersOf(all, same []writeEvent) []writeEvent {
	writers := map[string]bool{}
	for _, w := range same {
		writers[w.Service] = true
	}
	var out []writeEvent
	for _, w := range all {
		if writers[w.Service] {
			out = append(out, w)
		}
	}
	return out
}

func lastAt(ws []writeEvent) int64 {
	last := ws[0].At
	for _, w := range ws {
		last = max(last, w.At)
	}
	return last
}

func deletedAfter(later []writeEvent, last int64) *AtRead {
	for _, w := range later {
		if w.IsDelete && w.At >= last {
			v := noVerdict(stateStale, reasonDeleted)
			v.NewerAt = strp(w.ISO)
			return &v
		}
	}
	return nil
}

func newerWrite(later []writeEvent, key string, last int64) *AtRead {
	for _, w := range later {
		if w.IsDelete || w.VersionKey == key || !comparableKeys(key, w.VersionKey) || w.At <= last {
			continue
		}
		v := noVerdict(stateStale, reasonNewer)
		v.NewerAt = strp(w.ISO)
		v.NewerStepID = strp("step:" + w.StepSpanRef)
		if strings.HasPrefix(w.VersionKey, versionPrefix) {
			v.NewerVersionLabel = strp(w.VersionKey[2:])
		}
		return &v
	}
	return nil
}

func unclearLater(writes []writeEvent, key string, last int64) bool {
	for _, w := range writes {
		if !w.IsDelete && w.VersionKey != key && w.At >= last && (!comparableKeys(key, w.VersionKey) || w.At == last) {
			return true
		}
	}
	return false
}

// verdictOf is the verdict of one node over its writes (already cut at the time of the read).
func verdictOf(node stateNode, all []writeEvent) AtRead {
	if node.VersionKey == "" || node.Kind == "" {
		return noVerdict(stateUnknown, reasonNoVer)
	}
	same := sameVersionWrites(all, node.VersionKey)
	if len(same) == 0 {
		return noVerdict(stateUnknown, reasonNotYet)
	}
	writes := all
	if node.Kind == "chunk" {
		writes = ofWritersOf(all, same)
	}
	last := lastAt(same)
	later := sortedByTime(writes)
	if v := deletedAfter(later, last); v != nil {
		return *v
	}
	if v := newerWrite(later, node.VersionKey, last); v != nil {
		return *v
	}
	if unclearLater(writes, node.VersionKey, last) {
		return noVerdict(stateUnknown, reasonUnclear)
	}
	return noVerdict(stateCurrent, reasonLatest)
}

// liveWrites are the writes that make a version live: the deletes and the writes of the writer of the kind.
func liveWrites(named []writeEvent, kind string) []writeEvent {
	var out []writeEvent
	for _, w := range named {
		if writerKind, ok := stateWriters[kind]; w.IsDelete || (ok && w.StepKind == writerKind) {
			out = append(out, w)
		}
	}
	return out
}

func untilLimit(all []writeEvent, limit *int64) []writeEvent {
	if limit == nil {
		return all
	}
	var out []writeEvent
	for _, w := range all {
		if w.At <= *limit {
			out = append(out, w)
		}
	}
	return out
}

// statesAt is the verdict of each node by node key, over the writes by `kind\0ref`. At most maxJudged nodes, in the
// order given. With liveOnly only the writes that make a version live count.
func statesAt(nodes []stateNode, writes map[string][]writeEvent, limit *int64, liveOnly bool) map[string]AtRead {
	out := map[string]AtRead{}
	for _, n := range nodes[:min(len(nodes), maxJudged)] {
		all := writes[n.Kind+keySep+n.Ref]
		if liveOnly {
			all = liveWrites(all, n.Kind)
		}
		out[n.Key] = verdictOf(n, untilLimit(all, limit))
	}
	return out
}

// readLimit is the last microsecond of the millisecond of the read: the whole millisecond counts.
func readLimit(exact string) (int64, bool) {
	t, err := time.Parse(time.RFC3339Nano, exact)
	if err != nil {
		return 0, false
	}
	return t.UnixMicro()/1000*1000 + 999, true
}

// liveVersionsOf are the versions of a chunk or record that are live now: for each writer the version of its last
// write, unless that write is a delete. Distinct version keys, "" left out.
func liveVersionsOf(writes []writeEvent) []string {
	last := map[string]writeEvent{}
	for _, w := range sortedByTime(writes) {
		last[w.Service] = w
	}
	seen := map[string]bool{}
	out := []string{}
	for _, w := range last {
		if !w.IsDelete && w.VersionKey != "" && !seen[w.VersionKey] {
			seen[w.VersionKey] = true
			out = append(out, w.VersionKey)
		}
	}
	sort.Strings(out)
	return out
}

// versionStateOf is the state of a version now, by the reason of its verdict.
func versionStateOf(reason string) string {
	switch reason {
	case reasonLatest:
		return "current"
	case reasonDeleted:
		return "deleted"
	case reasonNewer:
		return "replaced"
	}
	return stateUnknown
}

// nodeVerdict is the verdict of a node of the chain, by node key.
type nodeVerdict struct {
	Key string
	AtRead
}

// chainOutcome is the verdict of the chain. Order of the rules: a stale node (the closest to the item gives the
// reason); a walk cut or more than maxChainNodes nodes; a node that cannot be ordered; no node with a version;
// otherwise current. A node with no version does not block current: it only counts in unjudged.
func chainOutcome(verdicts []nodeVerdict, nodeCount int, walkCut bool) (state, reason string, stale []string, unjudged int) {
	for _, v := range verdicts {
		switch {
		case v.State == stateStale:
			stale = append(stale, v.Key)
		case v.Reason == reasonNoVer:
			unjudged++
		}
	}
	state, reason = stateCurrent, "judged_current"
	switch {
	case len(stale) > 0:
		state, reason = stateStale, "newer_version"
		if first := firstStale(verdicts); first.Reason == reasonDeleted {
			reason = "deleted"
		}
	case walkCut || nodeCount > maxChainNodes:
		state, reason = stateUnknown, "chain_cut"
	case anyUnclear(verdicts):
		state, reason = stateUnknown, "unclear"
	case unjudged == len(verdicts):
		state, reason = stateUnknown, "no_versions"
	}
	if len(stale) > maxChainListed {
		stale = stale[:maxChainListed]
	}
	return state, reason, stale, unjudged
}

func firstStale(verdicts []nodeVerdict) nodeVerdict {
	for _, v := range verdicts {
		if v.State == stateStale {
			return v
		}
	}
	return nodeVerdict{}
}

func anyUnclear(verdicts []nodeVerdict) bool {
	for _, v := range verdicts {
		if v.Reason == reasonNotYet || v.Reason == reasonUnclear {
			return true
		}
	}
	return false
}

// closestNodes are the nodes by distance from the item, then key; at most maxChainNodes.
func closestNodes(nodes []stateNode) []stateNode {
	out := append([]stateNode(nil), nodes...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return collation.Compare(out[i].Key, out[j].Key) < 0
	})
	return out[:min(len(out), maxChainNodes)]
}

// chainGapsOf are the failed steps whose inputs did not get through, oldest first, with how many each lost.
func chainGapsOf(steps []lineageStep, artifacts map[int64]*stepArtifacts, spanRefOf map[int64]string) []ChainGap {
	missing := notThroughOf(steps, artifacts, supersededSteps(steps, artifacts))
	var failed []lineageStep
	for _, s := range steps {
		if _, ok := missing[s.RowID]; ok {
			failed = append(failed, s)
		}
	}
	sort.SliceStable(failed, func(i, j int) bool { return textOr(failed[i].StartedAt, "") < textOr(failed[j].StartedAt, "") })
	out := []ChainGap{}
	for _, s := range failed[:min(len(failed), maxChainListed)] {
		out = append(out, ChainGap{StepID: "step:" + spanRefOf[s.RowID], Name: s.StepName, NotThrough: len(missing[s.RowID])})
	}
	return out
}

// itemVersionKey is the version key a read item declares: a record's version, a chunk's hash, or "" for none.
func itemVersionKey(kind string, version *string, hash *string) string {
	if kind == "record" && version != nil {
		return versionPrefix + *version
	}
	if kind == "chunk" && hash != nil {
		return "h:" + *hash
	}
	return ""
}

// liveMatchOf is how a start with no declared version matches the live versions: none, one or several.
func liveMatchOf(count int) string {
	switch count {
	case 0:
		return "artifact"
	case 1:
		return "live"
	}
	return "ambiguous"
}

// consumptionMatchOf is how the turn that read an item matches the graph: the start match, or artifact.
func consumptionMatchOf(startMatch *string) string {
	if startMatch != nil && (*startMatch == "version" || *startMatch == "live" || *startMatch == "ambiguous") {
		return *startMatch
	}
	return "artifact"
}

// runEnd is an end of a run step that no pair joins: the step and the version.
type runEnd struct {
	step int64
	v    versionRef
}

func takenBy(x versionRef, by []runEnd) bool {
	for _, y := range by {
		if sameVersionOf(x, y.v) {
			return true
		}
	}
	return false
}

func hasStep(ends []runEnd, step int64) bool {
	for _, e := range ends {
		if e.step == step {
			return true
		}
	}
	return false
}

// pickRunStarts are the ends a run starts from: the ones taken from outside and those of its entry steps (forward), or
// the mirror image (backward).
func pickRunStarts(direction string, ins, outs []runEnd) []versionRef {
	first, second, firstBy, secondBy := ins, outs, outs, ins
	if direction != "forward" {
		first, second, firstBy, secondBy = outs, ins, ins, outs
	}
	var out []versionRef
	for _, e := range first {
		if !takenBy(e.v, firstBy) {
			out = append(out, e.v)
		}
	}
	for _, e := range second {
		if !hasStep(secondBy, e.step) {
			out = append(out, e.v)
		}
	}
	return out
}
