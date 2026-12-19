package analytics

import (
	"slices"
	"sort"
	"strings"
)

// Source state: was the source of the item still the published one when it was retrieved.

// The codes of one source event against the hash of the item.
const (
	codeNotObserved       = "source_not_observed"
	codeDeleted           = "source_deleted"
	codeVersionMatch      = "version_match"
	codeVersionMiss       = "version_mismatch"
	codeLevelVersionsOnly = "source_level_versions_only"
	codeNoPublished       = "no_published_hash"
	codeNoItemHash        = "no_item_hash"
	codeHashMatch         = "hash_match"
	codeHashMismatch      = "hash_mismatch"
	stateAmbiguous        = "ambiguous"
	reasonPollWindow      = "within_poll_window"
	reasonResyncGap       = "resync_gap"
	reasonMultipleIdx     = "multiple_indexes"
	reasonMultipleSrcs    = "multiple_sources"
)

// codeRank is the rank of a code in the choice of the published values: deletion first, then mismatches.
var codeRank = map[string]int{
	codeDeleted: 0, codeHashMismatch: 1, codeVersionMiss: 1, codeHashMatch: 2, codeVersionMatch: 2,
	codeNoItemHash: 3, codeNoPublished: 4, codeLevelVersionsOnly: 4, codeNotObserved: 5,
}

// lineageSource is one source (a writer or an observer) at cur and at nxt.
type lineageSource struct {
	name, writer string
	cur, nxt     *sourceEvt
	curCode      string
	nxtCode      string // empty when there is no nxt
	nxtPlay      bool
}

// sourceStateOutcome is the source state outcome of one scenario.
type sourceStateOutcome struct {
	state, reason string
	hash, version *string
	level         *string
	writer        *string
	seqs          []int64
}

// emptySourceOutcome is an outcome with no published hash, version, level, writer or seqs.
func emptySourceOutcome(state, reason string) sourceStateOutcome {
	return sourceStateOutcome{state: state, reason: reason, seqs: []int64{}}
}

// sourceStateGateOf is the outcome fixed before any source is read; ok is false when the sources decide.
func sourceStateGateOf(s evalSubject, env lineageEnv, rows []lineageSource, tq *int64) (sourceStateOutcome, bool) {
	switch {
	case s.kind == "unverifiable":
		return emptySourceOutcome(stateUnknown, "not_verifiable"), true
	case s.kind == "content_mismatch" || s.kind == "hash_ambiguous":
		return emptySourceOutcome(stateAmbiguous, s.kind), true
	case s.sourceID == nil:
		return emptySourceOutcome(stateUnknown, "no_source_id"), true
	case tq == nil:
		return emptySourceOutcome(stateUnknown, "no_retrieval_time"), true
	case !env.hasSourceReads:
		return emptySourceOutcome(stateUnknown, "no_source_signal"), true
	case len(rows) == 0:
		return emptySourceOutcome(stateUnknown, codeNotObserved), true
	}
	return sourceStateOutcome{}, false
}

// unknownReasonOf is the reason of an unknown outcome, by priority among the codes of the sources.
func unknownReasonOf(codes map[string]bool) string {
	for _, r := range []string{codeNoItemHash, codeNoPublished, codeLevelVersionsOnly} {
		if codes[r] {
			return r
		}
	}
	return codeNotObserved
}

// pickedRow is the event of a source in one scenario, with its code and the key that tells its publications apart.
type pickedRow struct {
	row  lineageSource
	code string
	evt  *sourceEvt
	key  *string
}

// pickRows is the event of each source in a scenario: the one named by flip is taken at nxt.
func pickRows(rows []lineageSource, flip *string) []pickedRow {
	out := make([]pickedRow, len(rows))
	for i, r := range rows {
		evt, code := r.cur, r.curCode
		if flip != nil && r.name == *flip && r.nxt != nil && r.nxtCode != "" {
			evt, code = r.nxt, r.nxtCode
		}
		p := pickedRow{row: r, code: code, evt: evt}
		switch {
		case code == codeVersionMatch || code == codeVersionMiss:
			version := "ver:"
			if evt != nil && evt.version != nil {
				version += *evt.version
			}
			p.key = &version
		case evt != nil:
			p.key = evt.sourceHash
		}
		out[i] = p
	}
	return out
}

// distinctKeys is how many different publications the sources of a scenario that carry a hash or version show.
func distinctKeys(picked []pickedRow) int {
	keys := map[string]bool{}
	for _, p := range picked {
		switch p.code {
		case codeHashMatch, codeHashMismatch, codeVersionMatch, codeVersionMiss:
			if p.key == nil {
				keys["\x00null"] = true
			} else {
				keys[*p.key] = true
			}
		}
	}
	return len(keys)
}

// combine is the source state outcome of the sources of one candidate hash for one scenario (flip, when set, names a source taken at
// nxt).
func combine(s evalSubject, env lineageEnv, rows []lineageSource, flip *string, tq *int64) sourceStateOutcome {
	if gated, ok := sourceStateGateOf(s, env, rows, tq); ok {
		return gated
	}
	picked := pickRows(rows, flip)
	codes := map[string]bool{}
	var seqs []int64
	for _, p := range picked {
		codes[p.code] = true
		if p.evt != nil {
			seqs = append(seqs, p.evt.seq)
		}
	}
	ordered := slices.Clone(picked)
	sort.SliceStable(ordered, func(i, j int) bool {
		if a, b := codeRank[ordered[i].code], codeRank[ordered[j].code]; a != b {
			return a < b
		}
		return ordered[i].row.name < ordered[j].row.name
	})
	out := publishedOf(ordered[0])
	out.seqs = append([]int64{}, seqs...)
	out.state, out.reason = combinedState(codes, distinctKeys(picked))
	return out
}

// publishedOf is the hash, version, level and writer the source that decides published.
func publishedOf(first pickedRow) sourceStateOutcome {
	out := sourceStateOutcome{writer: &first.row.writer}
	if first.key != nil && !strings.HasPrefix(*first.key, "ver:") {
		out.hash = first.key
	}
	if first.evt != nil {
		out.version, out.level = first.evt.version, &first.evt.level
	}
	return out
}

// combinedState is the state and reason of the codes of the sources and how many publications they show.
func combinedState(codes map[string]bool, publications int) (state, reason string) {
	switch {
	case codes[codeDeleted]:
		return stateStale, codeDeleted
	case publications > 1:
		return stateAmbiguous, reasonMultipleSrcs
	case codes[codeHashMismatch]:
		return stateStale, codeHashMismatch
	case codes[codeVersionMiss]:
		return stateStale, codeVersionMiss
	case codes[codeHashMatch]:
		return stateCurrent, codeHashMatch
	case codes[codeVersionMatch]:
		return stateCurrent, codeVersionMatch
	}
	return stateUnknown, unknownReasonOf(codes)
}

// sourceCodeOf is the code of one source event against the candidate hash h and the effective version of the item.
func sourceCodeOf(e sourceEvt, h, effVersion *string) string {
	switch {
	case e.op == "delete":
		return codeDeleted
	case e.origin == "pipeline" && (e.sourceHash == nil || h == nil) && versioned(e.version) && versioned(effVersion):
		if *e.version == *effVersion {
			return codeVersionMatch
		}
		return codeVersionMiss
	case e.level == levelVersionsOnly && e.origin == "observer":
		return codeLevelVersionsOnly
	case e.sourceHash == nil:
		return codeNoPublished
	case h == nil:
		return codeNoItemHash
	case *e.sourceHash == *h:
		return codeHashMatch
	}
	return codeHashMismatch
}

// versioned is whether a version is a real one: set and not `unversioned`.
func versioned(v *string) bool { return v != nil && *v != noVersion }

// sourceRowOf is the row of one source at cur and nxt around tq: a read is compared only with what was already there
// when it was read (cur); a later event is nxt and never makes it stale.
func sourceRowOf(name string, list []sourceEvt, tq int64, codeOf func(sourceEvt) string) lineageSource {
	ci, ni := around(list, tq)
	r := lineageSource{name: name, writer: name, curCode: codeNotObserved}
	if ci >= 0 {
		r.cur = &list[ci]
		r.curCode = codeOf(list[ci])
		r.writer = list[ci].sourceName
	}
	if ni >= 0 {
		r.nxt = &list[ni]
		r.nxtCode = codeOf(list[ni])
		if ci < 0 {
			r.writer = list[ni].sourceName
		}
	}
	r.nxtPlay = r.cur != nil && r.nxt != nil && (r.nxt.resync || tq >= r.nxt.windowStart)
	return r
}

// sourcesAreRead is whether the sources are read at all for the item.
func sourcesAreRead(s evalSubject, env lineageEnv, tq *int64) bool {
	return s.sourceID != nil && tq != nil && env.hasSourceReads &&
		s.kind != "unverifiable" && s.kind != "content_mismatch" && s.kind != "hash_ambiguous"
}

// sourceStateOfHash is the source state of the item for one candidate hash h, over every source with its scenarios.
func sourceStateOfHash(s evalSubject, env lineageEnv, sources *sourceGroups, h, effVersion *string, tq *int64) sourceStateOutcome {
	var rows []lineageSource
	if sourcesAreRead(s, env, tq) && sources != nil {
		codeOf := func(e sourceEvt) string { return sourceCodeOf(e, h, effVersion) }
		for _, n := range sources.names {
			rows = append(rows, sourceRowOf(n, sources.events[n], *tq, codeOf))
		}
	}
	base := combine(s, env, rows, nil, tq)
	var flips []lineageSource
	for _, r := range rows {
		if r.nxtPlay {
			flips = append(flips, r)
		}
	}
	sort.Slice(flips, func(i, j int) bool { return flips[i].name < flips[j].name })
	var differing []flipOutcome
	for _, r := range flips {
		if out := combine(s, env, rows, &r.name, tq); out.state != base.state {
			differing = append(differing, flipOutcome{row: r, out: out})
		}
	}
	if len(differing) == 0 || base.state == stateAmbiguous {
		return base
	}
	base.state = stateAmbiguous
	base.reason = reasonPollWindow
	if differing[0].row.nxt != nil && differing[0].row.nxt.resync {
		base.reason = reasonResyncGap
	}
	all := slices.Clone(base.seqs)
	for _, d := range differing {
		all = append(all, d.out.seqs...)
	}
	base.seqs = uniqSorted(all)
	return base
}

// flipOutcome is the outcome of a scenario that takes one source at nxt.
type flipOutcome struct {
	row lineageSource
	out sourceStateOutcome
}

// effectiveVersionOf is the version of the item: its span version, else the version of the latest live index event at
// or before tq.
func effectiveVersionOf(s evalSubject, index []indexEvt, tq *int64) *string {
	if s.spanVer != nil {
		return s.spanVer
	}
	if tq == nil {
		return nil
	}
	if e := newest(index, func(e indexEvt) bool { return e.observedAt <= *tq && e.op != "delete" }); e != nil {
		return e.version
	}
	return nil
}

// hashCandidate is a hash the item may have: where it comes from and the event that gives it.
type hashCandidate struct {
	hash   *string
	grp    string // cur, nxt
	resync bool
	seq    int64
	ord    int
}

// hashCandidatesOf is the candidate hashes of the item: its span hash, else those of the indexes at cur then nxt, else a
// null one.
func hashCandidatesOf(s evalSubject, perIndex []indexVerdict) []hashCandidate {
	if s.spanHash != nil {
		return []hashCandidate{{hash: s.spanHash, grp: "cur"}}
	}
	var cands []hashCandidate
	for _, p := range perIndex {
		if p.curCand && p.cur != nil {
			cands = append(cands, hashCandidate{hash: p.cur.sourceHash, grp: "cur", seq: p.cur.seq, ord: 1})
		}
	}
	for _, p := range perIndex {
		if p.nxtCand && p.nxt != nil {
			cands = append(cands, hashCandidate{hash: p.nxt.sourceHash, grp: "nxt", resync: p.nxt.resync, seq: p.nxt.seq, ord: 2})
		}
	}
	if len(cands) == 0 {
		cands = append(cands, hashCandidate{grp: "cur", ord: 3})
	}
	return cands
}

// candidateOutcome is the source state outcome of one candidate hash.
type candidateOutcome struct {
	cand hashCandidate
	out  sourceStateOutcome
}

// mergeCandidateOutcomes is the state and reason of the per-hashCandidate outcomes: the first hashCandidate's, or ambiguous when
// they disagree.
func mergeCandidateOutcomes(outs []candidateOutcome) (state, reason string) {
	states := map[string]bool{}
	for _, o := range outs {
		states[o.out.state] = true
	}
	if len(states) <= 1 {
		first := firstByOrd(outs)
		return first.out.state, first.out.reason
	}
	var amb []string
	curStates := map[string]bool{}
	resync := false
	for _, o := range outs {
		if o.out.state == stateAmbiguous {
			amb = append(amb, o.out.reason)
		}
		if o.cand.grp == "cur" {
			curStates[o.out.state] = true
		}
		resync = resync || (o.cand.grp == "nxt" && o.cand.resync)
	}
	switch {
	case len(amb) > 0:
		slices.Sort(amb)
		return stateAmbiguous, amb[0]
	case len(curStates) > 1:
		return stateAmbiguous, reasonMultipleIdx
	case resync:
		return stateAmbiguous, reasonResyncGap
	}
	return stateAmbiguous, reasonPollWindow
}

// firstByOrd is the outcome with the lowest hashCandidate order, the first of them on a tie.
func firstByOrd(outs []candidateOutcome) candidateOutcome {
	first := outs[0]
	for _, o := range outs[1:] {
		if o.cand.ord < first.cand.ord {
			first = o
		}
	}
	return first
}

// confidenceOf is unresolved when unknown, verified when an index agrees with the declared source and none conflicts, else observed.
func confidenceOf(state string, perIndex []indexVerdict) string {
	if state == stateUnknown {
		return "unresolved"
	}
	agree := slices.ContainsFunc(perIndex, func(p indexVerdict) bool { return p.indexAgrees })
	conflict := slices.ContainsFunc(perIndex, func(p indexVerdict) bool { return p.indexConflicts })
	if agree && !conflict {
		return "verified"
	}
	return "observed"
}

// hashOriginOf is where the hash of the item came from: its span, an index or nowhere.
func hashOriginOf(s evalSubject, perIndex []indexVerdict) *string {
	if s.spanHash != nil {
		return strp("span")
	}
	for _, p := range perIndex {
		if (p.curCand && p.cur != nil && p.cur.sourceHash != nil) || (p.nxtCand && p.nxt != nil && p.nxt.sourceHash != nil) {
			return strp("index")
		}
	}
	return nil
}
