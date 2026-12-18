package analytics

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// The lineage engine: the verdict of a retrieved item over the events of its chunk and of its source. Port of
// server/analytics/lineage.repo.ts. Pure: the events come from the repo, read from `span` and its child tables.

// Times are epoch microseconds.

// indexEvt is a change of one chunk in an index: a pipeline write or delete.
type indexEvt struct {
	seq int64
	// extraSeqs are the ledger seqs of the spans that completed it (the chunk span of a pipeline write).
	extraSeqs   []int64
	indexName   string
	chunkID     string
	op          string // insert, update, delete
	resync      bool
	observedAt  int64
	windowStart int64
	sourceID    *string
	version     *string
	sourceHash  *string
}

// sourceEvt is a publication of one source read by the pipeline.
type sourceEvt struct {
	seq int64
	// sourceName is the writer name; empty for a record.
	sourceName  string
	sourceID    string
	kind        string // document, record
	op          string // update, delete
	resync      bool
	origin      string // observer, pipeline
	level       string // levelVersionsOnly, levelContentHashes
	observedAt  int64
	windowStart int64
	sourceHash  *string
	version     *string
}

// chunkWrite is one index write or delete as the loader reads it.
type chunkWrite struct {
	Seq           int64   `json:"seq"`
	StepKind      string  `json:"step_kind"`
	ServiceName   *string `json:"service_name"`
	ChunkID       string  `json:"chunk_id"`
	At            float64 `json:"at"`
	SourceID      *string `json:"source_id"`
	SourceVersion *string `json:"source_version"`
	SourceHash    *string `json:"source_hash"`
	KeySeq        *int64  `json:"key_seq"`
}

// documentRead is the parse or delete of a document source by the pipeline, as the loader reads it.
type documentRead struct {
	Seq         int64
	StepKind    string
	ServiceName *string
	SourceID    string
	At          float64
	Hash        *string
	Version     *string
}

// lineageRecordWrite is the write of a record by the pipeline, as the loader reads it.
type lineageRecordWrite struct {
	Seq         int64
	ServiceName *string
	Ref         string
	At          float64
	Version     *string
}

// evalSubject is what a verdict reads about the item.
type evalSubject struct {
	// kind is chunk, record, resource, unverifiable, content_mismatch or hash_ambiguous.
	kind    string
	itemRef string
	// sourceID is `ctxflow.source_id` as the item declares it, or the id an index event of the chunk gave.
	sourceID *string
	// sourceKey is the bounded key of sourceID: the id the source events carry.
	sourceKey *string
	spanHash  *string
	spanVer   *string
	// t is the retrieval time; nil when the retrieval has none.
	t *int64
}

// lineageEnv is what the environment has: whether it records index events and source reads.
type lineageEnv struct {
	hasIndexWrites, hasSourceReads bool
	// firstObs is the first event time of each index name.
	firstObs map[string]int64
}

// The levels of a source observation: the observer saw versions only, or also the content hashes.
const (
	levelVersionsOnly  = "versions-only"
	levelContentHashes = "content-hashes"
)

const (
	declaredIDKey      = "ctxflow.source_id"
	declaredVersionKey = "ctxflow.source_version"
	declaredHashKey    = "ctxflow.source_hash"
	noVersion          = "unversioned"
	maxKeyLength       = 256
	hashedKeyPrefix    = "sha256:"
)

// boundKey bounds a natural key: a longer value (in UTF-16 code units), or any value that starts with `sha256:`, is
// `sha256:<hex of its UTF-8>`, as the ledger stores it.
func boundKey(value string) string {
	if len(utf16.Encode([]rune(value))) <= maxKeyLength && !strings.HasPrefix(value, hashedKeyPrefix) {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	return hashedKeyPrefix + hex.EncodeToString(sum[:])
}

// declaredValue is the value of a declared source attribute; nil when absent or empty.
func declaredValue(declared map[string]string, key string) *string {
	if v, ok := declared[key]; ok && v != "" {
		return &v
	}
	return nil
}

// uniqSorted is the distinct values, ascending; never nil.
func uniqSorted(xs []int64) []int64 {
	out := slices.Clone(xs)
	slices.Sort(out)
	return append(make([]int64, 0, len(out)), slices.Compact(out)...)
}

// floorTq is the instant of t at the 1 ms floor of OpenTelemetry, write-first on ties: the last instant of its ms.
func floorTq(t int64) int64 {
	ms := t / 1000
	if t < 0 && t%1000 != 0 {
		ms--
	}
	return ms*1000 + 999
}

// timed is an event with a time and a ledger seq.
type timed interface {
	time() int64
	ledgerSeq() int64
}

func (e indexEvt) time() int64      { return e.observedAt }
func (e indexEvt) ledgerSeq() int64 { return e.seq }
func (e sourceEvt) time() int64     { return e.observedAt }
func (e sourceEvt) ledgerSeq() int64 {
	return e.seq
}

// around is the last event at or before tq and the first after it, by time then seq; -1 for none.
func around[E timed](events []E, tq int64) (cur, nxt int) {
	cur, nxt = -1, -1
	for i, e := range events {
		if e.time() <= tq {
			if cur < 0 || later(e, events[cur]) {
				cur = i
			}
		} else if nxt < 0 || later(events[nxt], e) {
			nxt = i
		}
	}
	return cur, nxt
}

// later is whether a comes after b by time, then seq.
func later(a, b timed) bool {
	return a.time() > b.time() || (a.time() == b.time() && a.ledgerSeq() > b.ledgerSeq())
}

// newest is the event of the list that comes last by time then seq, among those that pass keep; nil for none.
func newest[E timed](events []E, keep func(E) bool) *E {
	var best *E
	for i := range events {
		if keep(events[i]) && (best == nil || later(events[i], *best)) {
			best = &events[i]
		}
	}
	return best
}

// indexEventsOf is the index events of the writes, by chunk id: the writes in time order, a write of a chunk already
// seen an update, else an insert; a delete is a delete.
func indexEventsOf(writes []chunkWrite) map[string][]indexEvt {
	sorted := slices.Clone(writes)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].At != sorted[j].At {
			return sorted[i].At < sorted[j].At
		}
		return sorted[i].Seq < sorted[j].Seq
	})
	out := map[string][]indexEvt{}
	seen := map[string]bool{}
	for _, w := range sorted {
		op := "delete"
		if w.StepKind != "delete" {
			op = "insert"
			if seen[w.ChunkID] {
				op = "update"
			}
			seen[w.ChunkID] = true
		}
		at := epochMicros(w.At)
		e := indexEvt{
			seq: w.Seq, extraSeqs: []int64{}, indexName: deref(w.ServiceName), chunkID: w.ChunkID, op: op,
			observedAt: at, windowStart: at, version: w.SourceVersion, sourceHash: w.SourceHash,
		}
		if w.KeySeq != nil {
			e.extraSeqs = []int64{*w.KeySeq}
		}
		if w.SourceID != nil {
			key := boundKey(*w.SourceID)
			e.sourceID = &key
		}
		out[w.ChunkID] = append(out[w.ChunkID], e)
	}
	return out
}

// epochMicros is a time of the read in microseconds.
func epochMicros(at float64) int64 { return int64(at + 0.5) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// sourceGroups are the events of one source, by source name, in the order the names first appear.
type sourceGroups struct {
	names  []string
	events map[string][]sourceEvt
}

func (g *sourceGroups) add(name string, e sourceEvt) {
	if g.events == nil {
		g.events = map[string][]sourceEvt{}
	}
	if _, ok := g.events[name]; !ok {
		g.names = append(g.names, name)
	}
	g.events[name] = append(g.events[name], e)
}

// all is every event of the source.
func (g *sourceGroups) all() []sourceEvt {
	var out []sourceEvt
	for _, n := range g.names {
		out = append(out, g.events[n]...)
	}
	return out
}

// documentEventsOf is the source events of the document reads, by source id (as the bounded key).
func documentEventsOf(reads []documentRead) map[string]*sourceGroups {
	out := map[string]*sourceGroups{}
	for _, r := range reads {
		deleted := r.StepKind == "delete"
		if !deleted && r.Hash == nil && r.Version == nil {
			continue
		}
		at := epochMicros(r.At)
		e := sourceEvt{
			seq: r.Seq, sourceName: deref(r.ServiceName), sourceID: boundKey(r.SourceID), kind: "document", op: "update",
			origin: "pipeline", level: levelVersionsOnly, observedAt: at, windowStart: at,
		}
		if deleted {
			e.op = "delete"
		} else {
			e.sourceHash, e.version = r.Hash, r.Version
			if r.Hash != nil {
				e.level = levelContentHashes
			}
		}
		pushSource(out, e, e.sourceName)
	}
	return out
}

// recordEventsOf is the source events of the record writes, by record ref; a record has the one group `""`.
func recordEventsOf(writes []lineageRecordWrite) map[string]*sourceGroups {
	out := map[string]*sourceGroups{}
	for _, w := range writes {
		at := epochMicros(w.At)
		pushSource(out, sourceEvt{
			seq: w.Seq, sourceName: deref(w.ServiceName), sourceID: w.Ref, kind: "record", op: "update", origin: "pipeline",
			level: levelVersionsOnly, observedAt: at, windowStart: at, version: w.Version,
		}, "")
	}
	return out
}

func pushSource(out map[string]*sourceGroups, e sourceEvt, name string) {
	g := out[e.sourceID]
	if g == nil {
		g = &sourceGroups{}
		out[e.sourceID] = g
	}
	g.add(name, e)
}

// sliceItem is a retrieved item of a slice with its turn (the trace) and the start of its call.
type sliceItem struct {
	LineageItem
	turn       string
	occurredAt *time.Time
}
