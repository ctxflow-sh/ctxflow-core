package analytics

import (
	"math"
	"slices"
)

// Chunk validity: was the chunk in the index when it was retrieved.

// indexVerdict is the chunk validity of one index and the candidates it gives to the source state.
type indexVerdict struct {
	indexName      string
	validity       string // valid, not_valid, unknown, ambiguous
	reason         string
	cur, nxt       *indexEvt
	nxtDecides     bool
	curCand        bool
	nxtCand        bool
	indexAgrees    bool
	indexConflicts bool
}

// chunkValidityResult is the validity of the item over every index that holds the chunk.
type chunkValidityResult struct {
	validity string
	reason   string
	perIndex []indexVerdict
}

// chunkValidityFixed is the validity fixed before any index event is read; ok is false when the events decide.
func chunkValidityFixed(s evalSubject, env lineageEnv, tq *int64) (validity, reason string, ok bool) {
	switch {
	case s.kind == "unverifiable":
		return "unknown", "not_verifiable", true
	case s.kind == "content_mismatch" || s.kind == "hash_ambiguous":
		return "ambiguous", s.kind, true
	case s.kind != "chunk":
		return "unknown", "not_a_chunk", true
	case tq == nil:
		return "unknown", "no_retrieval_time", true
	case !env.hasIndexWrites:
		return "unknown", "no_index_signal", true
	}
	return "", "", false
}

// indexValidityOf is the validity and reason of one index from the events around tq.
func indexValidityOf(cur, nxt *indexEvt, nxtPlay bool, tq int64, firstObs int64) (validity, reason string) {
	if cur == nil {
		switch {
		case tq < firstObs || (nxt != nil && (nxt.resync || nxt.op != "insert")):
			return "unknown", "never_observed"
		case nxtPlay:
			return "ambiguous", "within_poll_window"
		}
		return "not_valid", "not_indexed_yet"
	}
	if nxtPlay && nxt != nil && (cur.op == "delete") != (nxt.op == "delete") {
		if nxt.resync {
			return "ambiguous", "resync_gap"
		}
		return "ambiguous", "within_poll_window"
	}
	if cur.op == "delete" {
		return "not_valid", "deleted_before_t"
	}
	return "valid", "in_interval"
}

// indexAgreesOf is whether a live index event agrees with the subject: hash, source key and version all match.
func indexAgreesOf(s evalSubject, cur indexEvt) bool {
	return s.spanHash != nil && eq(cur.sourceHash, s.spanHash) &&
		(s.sourceKey == nil || eq(cur.sourceID, s.sourceKey)) &&
		(s.spanVer == nil || eq(cur.version, s.spanVer))
}

// indexConflictsOf is whether a live index event conflicts with the subject: any known field differs.
func indexConflictsOf(s evalSubject, cur indexEvt) bool {
	return differs(s.spanHash, cur.sourceHash) || differs(s.sourceKey, cur.sourceID) || differs(s.spanVer, cur.version)
}

// eq is whether both are set and equal.
func eq(a, b *string) bool { return a != nil && b != nil && *a == *b }

// differs is whether both are set and different.
func differs(a, b *string) bool { return a != nil && b != nil && *a != *b }

// sourceOk is whether the event names the source of the subject (or no source).
func sourceOk(s evalSubject, e indexEvt) bool {
	return s.sourceKey == nil || e.sourceID == nil || *e.sourceID == *s.sourceKey
}

// indexVerdictOf is the chunk validity of one index (the rules of one index, over the events of that index).
func indexVerdictOf(s evalSubject, env lineageEnv, indexName string, events []indexEvt, tq int64) indexVerdict {
	ci, ni := around(events, tq)
	var cur, nxt *indexEvt
	if ci >= 0 {
		cur = &events[ci]
	}
	if ni >= 0 {
		nxt = &events[ni]
	}
	firstObs := int64(math.MaxInt64)
	if v, ok := env.firstObs[indexName]; ok {
		firstObs = v
	}
	nxtPlay := nxt != nil && (nxt.resync || tq >= nxt.windowStart) && (cur != nil || !nxt.resync)
	validity, reason := indexValidityOf(cur, nxt, nxtPlay, tq, firstObs)
	live := cur != nil && cur.op != "delete"
	v := indexVerdict{
		indexName: indexName, validity: validity, reason: reason, cur: cur, nxt: nxt,
		nxtDecides: validity == "ambiguous" || reason == "not_indexed_yet",
		curCand:    live && sourceOk(s, *cur),
		nxtCand:    nxtPlay && live && nxt.op != "delete" && sourceOk(s, *nxt),
	}
	if live {
		v.indexAgrees, v.indexConflicts = indexAgreesOf(s, *cur), indexConflictsOf(s, *cur)
	}
	return v
}

// chunkValidityOf is the chunk validity of the item over every index that holds the chunk.
func chunkValidityOf(s evalSubject, env lineageEnv, events []indexEvt, tq *int64) chunkValidityResult {
	if validity, reason, ok := chunkValidityFixed(s, env, tq); ok {
		return chunkValidityResult{validity: validity, reason: reason}
	}
	var names []string
	byIndex := map[string][]indexEvt{}
	for _, e := range events {
		if _, ok := byIndex[e.indexName]; !ok {
			names = append(names, e.indexName)
		}
		byIndex[e.indexName] = append(byIndex[e.indexName], e)
	}
	perIndex := make([]indexVerdict, len(names))
	for i, n := range names {
		perIndex[i] = indexVerdictOf(s, env, n, byIndex[n], *tq)
	}
	validity, reason := chunkValidityCombine(perIndex)
	return chunkValidityResult{validity: validity, reason: reason, perIndex: perIndex}
}

// chunkValidityCombine is the validity and reason of the indexes together.
func chunkValidityCombine(perIndex []indexVerdict) (validity, reason string) {
	has := func(v string) bool {
		return slices.ContainsFunc(perIndex, func(p indexVerdict) bool { return p.validity == v })
	}
	firstOf := func(v string) string {
		var reasons []string
		for _, p := range perIndex {
			if p.validity == v {
				reasons = append(reasons, p.reason)
			}
		}
		slices.Sort(reasons)
		return reasons[0]
	}
	switch {
	case len(perIndex) == 0:
		return "unknown", "never_observed"
	case has("valid") && has("not_valid"):
		return "ambiguous", "multiple_indexes"
	case has("ambiguous"):
		return "ambiguous", firstOf("ambiguous")
	case has("valid"):
		return "valid", "in_interval"
	case has("not_valid"):
		return "not_valid", firstOf("not_valid")
	}
	return "unknown", "never_observed"
}
