package analytics

import (
	"slices"
	"sort"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// lineageVerdict is the verdict of one item at its retrieval time. index are the events of the chunk and sources those
// of its source, grouped by source name, both already restricted to the origins that count in the environment.
func lineageVerdict(s evalSubject, env lineageEnv, index []indexEvt, sources *sourceGroups) Verdict {
	var tq *int64
	if s.t != nil {
		v := floorTq(*s.t)
		tq = &v
	}
	chunk := chunkValidityOf(s, env, index, tq)
	eff := effectiveVersionOf(s, index, tq)
	cands := hashCandidatesOf(s, chunk.perIndex)
	outs := make([]candidateOutcome, len(cands))
	states := map[string]bool{}
	for i, c := range cands {
		outs[i] = candidateOutcome{cand: c, out: sourceStateOfHash(s, env, sources, c.hash, eff, tq)}
		states[outs[i].out.state] = true
	}
	first := firstByOrd(outs)
	state, reason := mergeCandidateOutcomes(outs)
	// A chunk deleted from the index at or before the read is stale whatever its source says.
	if chunk.validity == "not_valid" && chunk.reason == "deleted_before_t" && state != stateStale {
		state, reason = stateStale, "chunk_deleted"
	}
	indexSeqs := indexSeqsOf(chunk.perIndex)
	if len(states) > 1 {
		for _, o := range outs {
			if o.cand.seq > 0 {
				indexSeqs = append(indexSeqs, o.cand.seq)
			}
		}
	}
	var sourceSeqs []int64
	for _, o := range outs {
		sourceSeqs = append(sourceSeqs, o.out.seqs...)
	}
	indexSeqs, sourceSeqs = uniqSorted(indexSeqs), uniqSorted(sourceSeqs)
	return Verdict{
		Validity: chunk.validity, ValidityReasonCode: chunk.reason, SourceState: state, SourceReasonCode: reason,
		PublishedHash: first.out.hash, PublishedVersion: first.out.version, PublishedLevel: first.out.level,
		SourceName: first.out.writer, HashOrigin: hashOriginOf(s, chunk.perIndex), Confidence: confidenceOf(state, chunk.perIndex),
		IndexNames: indexNamesOf(chunk.perIndex), IndexEventSeqs: indexSeqs, SourceEventSeqs: sourceSeqs,
		IndexEvidenceSeqs: indexSeqs, SourceEvidenceSeqs: sourceSeqs, EvidenceSeqs: slices.Concat(indexSeqs, sourceSeqs),
	}
}

// indexSeqsOf is the ledger seqs of the index events that decide: the live one at cur, and the one at nxt when it decides.
func indexSeqsOf(perIndex []indexVerdict) []int64 {
	var seqs []int64
	for _, p := range perIndex {
		if p.cur != nil {
			seqs = append(seqs, p.cur.seq)
			seqs = append(seqs, p.cur.extraSeqs...)
		}
		if p.nxtDecides && p.nxt != nil {
			seqs = append(seqs, p.nxt.seq)
			seqs = append(seqs, p.nxt.extraSeqs...)
		}
	}
	return seqs
}

// indexNamesOf is the distinct index names of the verdicts, sorted.
func indexNamesOf(perIndex []indexVerdict) []string {
	names := make([]string, 0, len(perIndex))
	for _, p := range perIndex {
		names = append(names, p.indexName)
	}
	sort.Strings(names)
	return slices.Compact(names)
}

// subjectOf is the subject of an item: its kind (an item that cannot be verified is `unverifiable`), its declared source
// attributes, and its source key (the declared id bounded, else the one of an index event of the chunk before t).
func subjectOf(item LineageItem, chunkEvents []indexEvt) evalSubject {
	declaredID := declaredValue(item.Declared, declaredIDKey)
	s := evalSubject{
		kind: item.Kind, itemRef: item.ItemRef, sourceID: declaredID,
		spanHash: declaredValue(item.Declared, declaredHashKey), spanVer: declaredValue(item.Declared, declaredVersionKey), t: item.T,
	}
	if !item.Verifiable {
		s.kind = "unverifiable"
	}
	if declaredID != nil {
		key := wire.BoundKey(*declaredID)
		s.sourceKey = &key
	}
	if s.sourceKey == nil && item.T != nil && item.Kind == "chunk" {
		tq := floorTq(*item.T)
		hit := newest(chunkEvents, func(e indexEvt) bool { return e.observedAt <= tq && e.op != "delete" && e.sourceID != nil })
		if hit != nil {
			s.sourceKey, s.sourceID = hit.sourceID, hit.sourceID
		}
	}
	return s
}

// eventKindOf is the event kind an item reads: records read the record series, any other item the document one.
func eventKindOf(kind string) string {
	if kind == "record" {
		return "record"
	}
	return "document"
}

// sourceKeysOf is the keys to look up the source events of the items of one event kind: the bounded key of each source and
// its id as declared (the spans keep it as declared).
func sourceKeysOf(subjects []evalSubject, items []LineageItem, kind string) []string {
	var keys []string
	for n, s := range subjects {
		if s.sourceKey != nil && eventKindOf(items[n].Kind) == kind {
			keys = append(keys, *s.sourceKey)
			if s.sourceID != nil {
				keys = append(keys, *s.sourceID)
			}
		}
	}
	return keys
}

// latestSourceEvent is the newest source event of the source, any time; nil when none.
func latestSourceEvent(env lineageEnv, s evalSubject, sources *sourceGroups) *SourceEvent {
	if !env.hasSourceReads || s.sourceKey == nil || sources == nil {
		return nil
	}
	all := sources.all()
	e := newest(all, func(sourceEvt) bool { return true })
	if e == nil {
		return nil
	}
	return &SourceEvent{
		Seq: e.seq, SourceName: e.sourceName, Op: e.op, Level: e.level, ObservedAt: e.observedAt,
		SourceHash: e.sourceHash, Version: e.version,
	}
}

// itemSubjectOf is the subject as the readers see it.
func itemSubjectOf(s evalSubject) ItemSubject {
	return ItemSubject{
		Kind: s.kind, ItemRef: s.itemRef, SourceID: s.sourceID, SourceKey: s.sourceKey, SpanHash: s.spanHash,
		SpanVersion: s.spanVer, T: s.t,
	}
}
