//go:build integration

package analytics

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type lineageSuite struct {
	s *harness.Server
}

func TestLineage(t *testing.T) {
	l := &lineageSuite{s: harness.StartServer(t)}
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"gives current, stale by hash, stale by delete, unknown, ambiguous and applies a late event", l.goldenTimeline},
		{"gives the state of the source now (latest) without changing chunk validity or stale context", l.latestState},
		{"is unavailable, never 0, when retrieval ids and source reads exist but no item has a known state", l.unavailableNever0},
		{"gives stale_context to a record read at v7 after the pipeline wrote v8, and current to one read at the written v8 (data.write, C-E)", l.recordWrite},
		{"gives current to a record read that starts in the same millisecond as the end of the write of that version (OTel ms floor)", l.recordMsTie},
	} {
		t.Run(c.name, c.run)
	}
}

type metricCoverage struct {
	Total      int `json:"total"`
	Known      int `json:"known"`
	Ambiguous  int `json:"ambiguous"`
	KnownByLvl struct {
		VersionsOnly  int `json:"versionsOnly"`
		ContentHashes int `json:"contentHashes"`
	} `json:"knownByLevel"`
	Sources struct {
		Known     int `json:"known"`
		Retrieved int `json:"retrieved"`
	} `json:"sources"`
	Unknown []struct {
		ReasonCode string `json:"reasonCode"`
		Count      int    `json:"count"`
	} `json:"unknown"`
}

// staleMetric is the stale-context metric of the environment.
type staleMetric struct {
	ID          string          `json:"id"`
	Status      string          `json:"status"`
	Numerator   *int            `json:"numerator"`
	Denominator *int            `json:"denominator"`
	Ratio       *float64        `json:"ratio"`
	UnlockedBy  *string         `json:"unlockedBy"`
	Coverage    *metricCoverage `json:"coverage"`
}

// staleContext reads the stale context of the environment as GET .../metrics returns it.
func (e *lineageEnv) staleContext(t *testing.T) staleMetric {
	t.Helper()
	metrics := harness.OK[struct {
		Metrics []staleMetric `json:"metrics"`
	}](t, harness.Get(t, e.s, e.cred, e.tenant.API()+"/metrics?"+harness.Window))
	return harness.Find(t, metrics.Metrics, "metric stale-context", func(m staleMetric) bool { return m.ID == "stale-context" })
}

type omission struct {
	Kind       string `json:"kind"`
	Subject    string `json:"subject"`
	ReasonCode string `json:"reasonCode"`
	TurnRef    string `json:"turnRef"`
	Evidence   struct {
		ContextItemRefs []string `json:"contextItemRefs"`
		ToolCallIDs     []string `json:"toolCallIds"`
		EvidenceIDs     []int    `json:"evidenceIds"`
	} `json:"evidence"`
}

type omissionPage struct {
	Items       []omission                    `json:"items"`
	Unavailable []harness.UnavailableOmission `json:"unavailable"`
}

// staleOmissions reads the stale_context omissions of the environment.
func (e *lineageEnv) staleOmissions(t *testing.T) omissionPage {
	t.Helper()
	return harness.OK[omissionPage](t, harness.Get(t, e.s, e.cred, e.tenant.API()+"/omissions?"+harness.Window+"&kind=stale_context"))
}

// omissionKind is a kind of omission in the summary.
type omissionKind struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Count  *int   `json:"count"`
}

// omissionSummary is GET .../omissions/summary.
type omissionSummary struct {
	Kinds []omissionKind `json:"kinds"`
}

// staleSummary is the stale_context row of GET .../omissions/summary.
func (e *lineageEnv) staleSummary(t *testing.T) (status string, count *int) {
	t.Helper()
	summary := harness.OK[omissionSummary](t, harness.Get(t, e.s, e.cred, e.tenant.API()+"/omissions/summary?"+harness.Window))
	row := harness.Find(t, summary.Kinds, "stale_context in the summary", func(k omissionKind) bool { return k.Kind == "stale_context" })
	return row.Status, row.Count
}

type conversationOmissions struct {
	Unavailable []harness.UnavailableOmission `json:"omissionKindsUnavailable"`
}

// conversations reads the conversations of the environment.
func (e *lineageEnv) conversations(t *testing.T) []conversationOmissions {
	t.Helper()
	return harness.OK[page[conversationOmissions]](t, harness.Get(t, e.s, e.cred, e.tenant.API()+"/conversations?"+harness.Window)).Items
}

// assertPair fails unless the pair of fields of the item is the wanted one; what names the item and field the pair.
func assertPair(t *testing.T, what, field string, gotState, gotReason, wantState, wantReason string) {
	t.Helper()
	if gotState != wantState || gotReason != wantReason {
		t.Errorf("%s: %s %s/%s, want %s/%s", what, field, gotState, gotReason, wantState, wantReason)
	}
}

// assertVerdict fails unless the item has the stale context state and reason.
func assertVerdict(t *testing.T, what string, l harness.Lineage, state, reason string) {
	t.Helper()
	assertPair(t, what, "stale context", l.SourceState, l.SourceReasonCode, state, reason)
}

// assertValidity fails unless the item has the chunk validity and reason.
func assertValidity(t *testing.T, what string, l harness.Lineage, validity, reason string) {
	t.Helper()
	assertPair(t, what, "validity", l.Validity, l.ValidityReasonCode, validity, reason)
}

// goldenEvents is the events the golden timeline observes.
func goldenEvents() []ingestEvent {
	return []ingestEvent{
		// Source "corpus", doc-1: baseline v1, v2 and v3 after a lag, then deleted.
		src("corpus", "doc-1", "insert", "08:00:00", hash1, "v1"),
		src("corpus", "doc-1", "update", "08:10:10", hash2, "v2"),
		src("corpus", "doc-1", "update", "08:20:10", hash3, "v3"),
		src("corpus", "doc-1", "delete", "08:30:10", "", "v3"),
		// doc-2: baseline, then another hash after an outage.
		src("corpus", "doc-2", "insert", "08:00:00", hash1, ""),
		src("corpus", "doc-2", "update", "08:40:00", hash9, ""),
		// doc-4 in two sources with different hashes; one of them deletes it later.
		src("corpus", "doc-4", "insert", "08:00:00", hash1, ""),
		src("mirror", "doc-4", "insert", "08:00:00", hash2, ""),
		src("corpus", "doc-4", "delete", "08:30:10", "", ""),
		// doc-5 is only seen at level versions-only (no hash of the original).
		src("corpus", "doc-5", "insert", "08:00:00", "", ""),
		// Index "idx": chunk-1 keeps the declared source hash of doc-1; chunk-3 is deleted at 08:10:10.
		idx("idx", "chunk-1", "insert", "08:00:00", "doc-1", hash1),
		idx("idx", "chunk-3", "insert", "08:00:00", "", ""),
		idx("idx", "chunk-3", "delete", "08:10:10", "", ""),
		// Events of "late-idx" start at 08:30: before that nothing is known (never_observed).
		idx("late-idx", "chunk-4", "insert", "08:30:00", "", ""),
		// "idx" is watched since 08:00; chunk-5 appears at 08:25, outside any window of t = 08:05.
		idx("idx", "chunk-5", "insert", "08:25:10", "", ""),
		// chunk-6: two indexes with other declared source hashes of doc-1 (the span gives none).
		idx("a", "chunk-6", "insert", "08:00:00", "doc-1", hash1),
		idx("b", "chunk-6", "insert", "08:00:00", "doc-1", hash2),
		// chunk-7: the declared source hash changes H1 -> H2 inside the window of t = 08:05:05.
		idx("idx", "chunk-7", "insert", "08:00:00", "doc-1", hash1),
		idx("idx", "chunk-7", "update", "08:05:10", "doc-1", hash2),
		// chunk-8: first seen at 08:25:10, t = 08:25:05 is inside its window: its hash is not a candidate before any observed interval.
		idx("idx", "chunk-8", "insert", "08:25:10", "doc-1", hash2),
		// chunk-9: a baseline changes the declared source hash after t.
		idx("idx", "chunk-9", "insert", "08:00:00", "doc-1", hash1),
		idx("idx", "chunk-9", "update", "08:05:10", "doc-1", hash2),
		// chunk-10: the interval at t has no hash, the next event has one.
		idx("idx", "chunk-10", "insert", "08:00:00", "doc-1", ""),
		idx("idx", "chunk-10", "update", "08:05:10", "doc-1", hash2),
		// chunk-11: its interval declares another source id (doc-9) than the span (doc-1).
		idx("idx", "chunk-11", "insert", "08:00:00", "doc-9", hash1),
		// Bounded keys (longer than 256 characters, or starting with "sha256:").
		src("corpus", long, "insert", "08:00:00", hash1, ""),
		src("corpus", "sha256:prefixed", "insert", "08:00:00", hash1, ""),
		idx("idx", long, "insert", "08:00:00", long, hash1),
		// doc-12: corpus changes H1 -> H2 inside the window while mirror stays at H1.
		src("corpus", "doc-12", "insert", "08:00:00", hash1, ""),
		src("corpus", "doc-12", "update", "08:10:10", hash2, ""),
		src("mirror", "doc-12", "insert", "08:00:00", hash1, ""),
		// doc-13: mirror already deleted it, corpus deletes it inside the window: the combined outcome (deletion wins) is stale either way.
		src("corpus", "doc-13", "insert", "08:00:00", hash1, ""),
		src("corpus", "doc-13", "delete", "08:10:10", "", ""),
		src("mirror", "doc-13", "insert", "08:00:00", hash1, ""),
		src("mirror", "doc-13", "delete", "08:02:00", "", ""),
		// doc-6: a content-hashes level event with no source hash.
		src("corpus", "doc-6", "insert", "08:00:00", "", ""),
		// chunk-2 is in index "a" and was deleted from index "b" at 08:02.
		idx("a", "chunk-2", "insert", "08:00:00", "", ""),
		idx("b", "chunk-2", "insert", "07:00:00", "", ""),
		idx("b", "chunk-2", "delete", "08:02:00", "", ""),
	}
}

// goldenRetrievals is the 32 turns of the golden timeline, one item each.
func goldenRetrievals() []retrieval {
	r := func(label, t, chunk, sourceID, sourceHash string) retrieval {
		return retrieval{label: label, t: t, chunk: chunk, sourceID: sourceID, sourceHash: sourceHash}
	}
	return []retrieval{
		r("before-first", "07:59:00", "chunk-1", "doc-1", hash1), r("current", "08:05:00", "chunk-1", "doc-1", hash1),
		r("stale-hash", "08:15:00", "chunk-1", "doc-1", hash1), r("window", "08:10:05", "chunk-1", "doc-1", hash1),
		r("current-v3", "08:25:00", "chunk-1", "doc-1", hash3), r("stale-delete", "08:35:00", "chunk-1", "doc-1", hash3),
		r("resync-gap", "08:20:00", "chunk-x", "doc-2", hash1), r("multi-source", "08:05:00", "chunk-x", "doc-4", hash1),
		r("delete-wins", "08:35:00", "chunk-x", "doc-4", hash2), r("n1", "08:05:00", "chunk-x", "doc-5", hash1),
		r("no-item-hash", "08:05:00", "chunk-x", "doc-2", ""), r("no-source-id", "08:05:00", "chunk-x", "", ""),
		r("index-hash", "08:05:00", "chunk-1", "doc-1", ""), r("index-window", "08:10:05", "chunk-3", "", ""),
		r("index-deleted", "08:15:00", "chunk-3", "", ""), r("multi-index", "08:05:00", "chunk-2", "", ""),
		r("events-later", "08:05:00", "chunk-4", "", ""), r("not-indexed-yet", "08:05:00", "chunk-5", "", ""),
		r("conflicting-indexes", "08:05:00", "chunk-6", "doc-1", ""), r("index-hash-window", "08:05:05", "chunk-7", "doc-1", ""),
		r("no-published-hash", "08:05:00", "chunk-x", "doc-6", hash1), r("hash-before-observation", "08:25:05", "chunk-8", "doc-1", ""),
		r("hash-resync-gap", "08:05:00", "chunk-9", "doc-1", ""), r("c1-conflict-hash", "08:05:00", "chunk-1", "doc-1", hash2),
		r("c1-conflict-id", "08:05:00", "chunk-1", "doc-2", hash1), r("unhashed-cur-hashed-nxt", "08:05:05", "chunk-10", "doc-1", ""),
		r("other-source-interval", "08:05:00", "chunk-11", "doc-1", ""), r("long-keys", "08:05:00", long, long, hash1),
		r("prefixed-key", "08:05:00", "chunk-x", "sha256:prefixed", hash1), r("combined-changes", "08:10:05", "chunk-x", "doc-12", hash1),
		r("combined-same", "08:10:05", "chunk-x", "doc-13", hash1), r("late", "08:05:00", "chunk-x", "doc-3", hash1),
	}
}

func (l *lineageSuite) goldenTimeline(t *testing.T) {
	e := newLineageEnv(t, l.s, "lineage")
	b := &lineageBuilder{}
	e.ingest(t, b.ingestBody(goldenEvents()...))
	e.retrieve(t, goldenRetrievals()...)

	l.checkStaleStates(t, e)
	l.checkValidity(t, e)
	l.checkIndexDeclaredHashes(t, e)
	staleContext := l.checkMetric(t, e)
	l.checkOmissions(t, e, staleContext)
	l.checkLateEvent(t, e, b)
}

// checkStaleStates checks the stale context states and reasons, and what a decision carries.
func (l *lineageSuite) checkStaleStates(t *testing.T, e *lineageEnv) {
	for _, c := range []struct{ label, state, reason string }{
		{"before-first", "unknown", "source_not_observed"},
		{"current", "current", "hash_match"},
		{"stale-hash", "stale", "hash_mismatch"},
		// A poll window (since) has no span form; an ingest event is exact, so at 08:10:05 the v2 read of 08:10:10 is not
		// published yet and the item is current.
		{"window", "current", "hash_match"},
		{"current-v3", "current", "hash_match"},
		{"stale-delete", "stale", "source_deleted"},
		// A resync baseline has no span form (same as "window": the exact event is current).
		{"resync-gap", "current", "hash_match"},
		{"multi-source", "ambiguous", "multiple_sources"},
		{"delete-wins", "stale", "source_deleted"},
		// A parse that declares only a version carries no hash to compare, so the reason is no_published_hash.
		{"n1", "unknown", "no_published_hash"},
		{"no-item-hash", "unknown", "no_item_hash"},
		{"no-source-id", "unknown", "no_source_id"},
		{"index-hash", "current", "hash_match"},
		{"late", "unknown", "source_not_observed"},
	} {
		assertVerdict(t, c.label, e.lineage(t, c.label), c.state, c.reason)
	}

	// The decision carries the published version, the hash origin and the evidence.
	stale := e.lineage(t, "stale-hash")
	harness.Equal(t, "decision", [4]string{harness.TextOr(stale.T, ""), harness.TextOr(stale.TOrigin, ""), stale.Confidence, harness.TextOr(stale.HashOrigin, "")},
		[4]string{"2027-01-15T08:15:00.100Z", "tool_call", "verified", "span"})
	harness.Equal(t, "published", stale.Published, harness.Published{
		SourceName: new("corpus"), Hash: new(hash2), Version: new("v2"), Level: new("content-hashes"),
	})
	harness.Equal(t, "source events", len(stale.SourceEventIDs), 1)
	if len(stale.EvidenceIDs) == 0 {
		t.Error("the decision has no evidence")
	}
	indexHash := e.lineage(t, "index-hash")
	harness.Equal(t, "index hash", [2]string{harness.TextOr(indexHash.HashOrigin, ""), indexHash.Confidence}, [2]string{"index", "observed"})
}

// checkValidity checks the chunk validity and reason, never confused with stale context.
func (l *lineageSuite) checkValidity(t *testing.T, e *lineageEnv) {
	for _, c := range []struct{ label, validity, reason string }{
		{"current", "valid", "in_interval"},
		{"before-first", "unknown", "never_observed"},
		// No poll window in a span; the exact delete is at 08:10:10, after t.
		{"index-window", "valid", "in_interval"},
		{"index-deleted", "not_valid", "deleted_before_t"},
		{"multi-index", "ambiguous", "multiple_indexes"},
		// Before the first observation nothing is inferred; the proof of "not there yet" needs a watcher.
		{"events-later", "unknown", "never_observed"},
		{"not-indexed-yet", "not_valid", "not_indexed_yet"},
	} {
		assertValidity(t, c.label, e.lineage(t, c.label), c.validity, c.reason)
	}
	// The future insert that proves the chunk was not there yet is in the evidence.
	notYet := e.lineage(t, "not-indexed-yet")
	harness.Equal(t, "index events", len(notYet.IndexEventIDs), 1)
	if len(notYet.EvidenceIDs) == 0 {
		t.Error("not-indexed-yet has no evidence")
	}
}

// checkIndexDeclaredHashes checks the declared source hashes of the index (the span gives none), and bounded keys.
func (l *lineageSuite) checkIndexDeclaredHashes(t *testing.T, e *lineageEnv) {
	assertVerdict(t, "conflicting-indexes", e.lineage(t, "conflicting-indexes"), "ambiguous", "multiple_indexes")
	// The declared source change H1 -> H2 is at 08:05:10, after t (08:05:05), so the exact event in force at t is H1: current.
	hashWindow := e.lineage(t, "index-hash-window")
	assertValidity(t, "index-hash-window", hashWindow, "valid", "in_interval")
	assertVerdict(t, "index-hash-window", hashWindow, "current", "hash_match")
	harness.Equal(t, "hash origin", harness.TextOr(hashWindow.HashOrigin, ""), "index")
	harness.Equal(t, "index events", len(hashWindow.IndexEventIDs), 1)
	assertVerdict(t, "no-published-hash", e.lineage(t, "no-published-hash"), "unknown", "no_published_hash")

	// No hash from a future insert alone: the exact insert is at 08:25:10, after t, so the chunk was not indexed yet.
	notIndexed := e.lineage(t, "hash-before-observation")
	harness.Equal(t, "validity of hash-before-observation", notIndexed.Validity, "not_valid")
	assertVerdict(t, "hash-before-observation", notIndexed, "unknown", "no_item_hash")
	harness.Equal(t, "hash origin", notIndexed.HashOrigin, (*string)(nil))
	assertVerdict(t, "hash-resync-gap", e.lineage(t, "hash-resync-gap"), "current", "hash_match")
	conflictHash := e.lineage(t, "c1-conflict-hash")
	harness.Equal(t, "state of c1-conflict-hash", conflictHash.SourceState, "stale")
	harness.Equal(t, "confidence", conflictHash.Confidence, "observed")
	conflictID := e.lineage(t, "c1-conflict-id")
	harness.Equal(t, "state of c1-conflict-id", conflictID.SourceState, "current")
	harness.Equal(t, "confidence", conflictID.Confidence, "observed")

	// With exact events the interval at t has no hash and the later hashed event is not in force yet, so there is no hash
	// to compare. An interval of another source id gives no hash at all.
	mixed := e.lineage(t, "unhashed-cur-hashed-nxt")
	assertVerdict(t, "unhashed-cur-hashed-nxt", mixed, "unknown", "no_item_hash")
	harness.Equal(t, "index events", len(mixed.IndexEventIDs), 1)
	other := e.lineage(t, "other-source-interval")
	assertVerdict(t, "other-source-interval", other, "unknown", "no_item_hash")
	harness.Equal(t, "hash origin", other.HashOrigin, (*string)(nil))

	// Bounded keys are found from the raw declared ids.
	longKeys := e.lineage(t, "long-keys")
	harness.Equal(t, "validity of long-keys", longKeys.Validity, "valid")
	assertVerdict(t, "long-keys", longKeys, "current", "hash_match")
	assertVerdict(t, "prefixed-key", e.lineage(t, "prefixed-key"), "current", "hash_match")
	// The outcome is combined over all sources: at t both read H1, so the item is current on 2 events.
	changes := e.lineage(t, "combined-changes")
	assertVerdict(t, "combined-changes", changes, "current", "hash_match")
	harness.Equal(t, "source events", len(changes.SourceEventIDs), 2)
	assertVerdict(t, "combined-same", e.lineage(t, "combined-same"), "stale", "source_deleted")
}

// checkMetric checks stale context over the 32 turns, one item each: 6 stale (3 deleted, 1 chunk deleted, 2 hash), 11
// current, 2 ambiguous (several sources, several indexes), 13 unknown. The rate counts the known ones only and the
// coverage says what is left out. Health reads the same slice.
func (l *lineageSuite) checkMetric(t *testing.T, e *lineageEnv) staleMetric {
	staleContext := e.staleContext(t)
	assertStaleContext(t, staleContext, 6, 17)
	cov := harness.Deref(t, staleContext.Coverage, "coverage")
	harness.Equal(t, "coverage", [6]int{cov.Total, cov.Known, cov.Ambiguous, cov.KnownByLvl.VersionsOnly, cov.KnownByLvl.ContentHashes, cov.Sources.Known},
		[6]int{32, 17, 2, 3, 13, 7})
	harness.Equal(t, "retrieved sources", cov.Sources.Retrieved, 10)
	var unknown []string
	for _, u := range cov.Unknown {
		unknown = append(unknown, fmt.Sprintf("%s=%d", u.ReasonCode, u.Count))
	}
	harness.Equal(t, "unknown", unknown, []string{"no_source_id=5", "no_item_hash=4", "no_published_hash=2", "source_not_observed=2"})
	harness.Equal(t, "ratio", harness.Deref(t, staleContext.Ratio, "ratio"), 6.0/17)
	if by := harness.TextOr(staleContext.UnlockedBy, ""); !strings.Contains(by, "ctxflow.source_id") {
		t.Errorf("unlockedBy %q does not name ctxflow.source_id", by)
	}
	// Health's freshness by turn reads the same slice: one item per turn, so the same 6 of 17.
	freshness := healthOf(t, e.s, e.cred, e.tenant).Data.Freshness
	harness.Equal(t, "freshness by turn", figureValue[struct {
		Turns ratio `json:"turns"`
	}](t, freshness).Turns, ratio{Numerator: 6, Denominator: 17})
	return staleContext
}

// assertStaleContext fails unless the metric is partial with the numerator over the denominator.
func assertStaleContext(t *testing.T, m staleMetric, numerator, denominator int) {
	t.Helper()
	got := [3]any{m.Status, harness.Deref(t, m.Numerator, "numerator"), harness.Deref(t, m.Denominator, "denominator")}
	harness.Equal(t, "stale context", got, [3]any{"partial", numerator, denominator})
}

// checkOmissions checks one stale_context omission per stale item, with the reason and the deciding evidence, and that
// the summary and the conversations agree with the metric.
func (l *lineageSuite) checkOmissions(t *testing.T, e *lineageEnv, staleContext staleMetric) {
	before := e.staleOmissions(t)
	harness.Equal(t, "unavailable", len(before.Unavailable), 0)
	var reasons []string
	for _, o := range before.Items {
		reasons = append(reasons, o.ReasonCode)
		harness.Equal(t, "kind", o.Kind, "stale_context")
		if o.Subject == "" {
			t.Error("an omission with no subject")
		}
		harness.Equal(t, "context items", len(o.Evidence.ContextItemRefs), 1)
		harness.Equal(t, "tool calls", len(o.Evidence.ToolCallIDs), 1)
		if len(o.Evidence.EvidenceIDs) <= 2 {
			t.Errorf("omission %s has %d evidence ids, want more than 2", o.Subject, len(o.Evidence.EvidenceIDs))
		}
	}
	slices.Sort(reasons)
	harness.Equal(t, "reasons", reasons, []string{"chunk_deleted", "hash_mismatch", "hash_mismatch", "source_deleted", "source_deleted", "source_deleted"})
	staleTurn := harness.Find(t, before.Items, "omission of stale-hash", func(o omission) bool { return o.TurnRef == e.turns["stale-hash"] })
	harness.Equal(t, "stale-hash omission", [2]string{staleTurn.ReasonCode, staleTurn.Subject}, [2]string{"hash_mismatch", "chunk-1"})
	for _, id := range e.lineage(t, "stale-hash").EvidenceIDs {
		if !slices.Contains(staleTurn.Evidence.EvidenceIDs, id) {
			t.Errorf("the omission lacks the evidence %d of the decision", id)
		}
	}

	// The summary count is the numerator of stale context (one rule, two read paths), and so are the conversation counts:
	// stale_context is available because some item is known.
	status, count := e.staleSummary(t)
	harness.Equal(t, "summary", [2]any{status, harness.Deref(t, count, "count")}, [2]any{"available", harness.Deref(t, staleContext.Numerator, "numerator")})
	for _, c := range e.conversations(t) {
		for _, k := range c.Unavailable {
			if k.Kind == "stale_context" {
				t.Error("a conversation lists stale_context as unavailable")
			}
		}
	}
}

// checkLateEvent checks that a source.version that arrives after the turn changes the verdict on the next query: the
// metric and the omissions change with no recalculation.
func (l *lineageSuite) checkLateEvent(t *testing.T, e *lineageEnv, b *lineageBuilder) {
	e.ingest(t, b.ingestBody(src("corpus", "doc-3", "insert", "08:01:00", hash2, "")))
	assertVerdict(t, "late", e.lineage(t, "late"), "stale", "hash_mismatch")
	staleContext := e.staleContext(t)
	assertStaleContext(t, staleContext, 7, 18)
	cov := harness.Deref(t, staleContext.Coverage, "coverage")
	harness.Equal(t, "coverage", [3]int{cov.Known, cov.Sources.Known, cov.Sources.Retrieved}, [3]int{18, 8, 10})
	for _, u := range cov.Unknown {
		if u.ReasonCode == "source_not_observed" && u.Count == 2 {
			t.Error("two items are still unknown as source_not_observed")
		}
	}
	_, count := e.staleSummary(t)
	harness.Equal(t, "summary", harness.Deref(t, count, "count"), 7)
	after := e.staleOmissions(t)
	harness.Equal(t, "omissions", len(after.Items), 7)
	late := harness.Find(t, after.Items, "omission of late", func(o omission) bool { return o.TurnRef == e.turns["late"] })
	harness.Equal(t, "late omission", [2]string{late.ReasonCode, late.Subject}, [2]string{"hash_mismatch", "chunk-x"})
}
