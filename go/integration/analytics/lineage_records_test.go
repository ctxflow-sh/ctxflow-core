//go:build integration

package analytics

import (
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (l *lineageSuite) latestState(t *testing.T) {
	e := newLineageEnv(t, l.s, "lineage-latest")
	b := &lineageBuilder{}
	corpus := func(key, op, time, hash, version string) ingestEvent {
		return src("corpus", key, op, time, hash, version)
	}
	e.ingest(t, b.ingestBody(
		// doc-a: v2 published at 08:10, so an item served H1 at 08:15 is stale by hash.
		corpus("doc-a", "insert", "08:00:00", hash1, "v1"), corpus("doc-a", "update", "08:10:10", hash2, "v2"),
		// doc-b: deleted at 08:10.
		corpus("doc-b", "insert", "08:00:00", hash1, "v1"), corpus("doc-b", "delete", "08:10:10", "", "v1"),
		// doc-c: current at 08:05, changed at 08:20 (after the retrieval).
		corpus("doc-c", "insert", "08:00:00", hash1, "v1"), corpus("doc-c", "update", "08:20:10", hash2, "v2"),
		// doc-d: never changes.
		corpus("doc-d", "insert", "08:00:00", hash1, "v1"),
	))
	e.retrieve(t,
		retrieval{label: "stale-hash", t: "08:15:00", chunk: "chunk-a", sourceID: "doc-a", sourceHash: hash1},
		retrieval{label: "stale-delete", t: "08:15:00", chunk: "chunk-b", sourceID: "doc-b", sourceHash: hash1},
		retrieval{label: "current-changed-later", t: "08:05:00", chunk: "chunk-c", sourceID: "doc-c", sourceHash: hash1},
		retrieval{label: "current-unchanged", t: "08:05:00", chunk: "chunk-d", sourceID: "doc-d", sourceHash: hash1},
		retrieval{label: "never-observed", t: "08:05:00", chunk: "chunk-x", sourceID: "doc-missing", sourceHash: hash1},
		retrieval{label: "no-source-id", t: "08:05:00", chunk: "chunk-y"},
	)
	observedAt := func(time string) string { return scenarioDay + "T" + time + ".000Z" }
	// latest is the newest state of a source as a line.
	latest := func(label string) string {
		l := e.lineage(t, label)
		if l.Latest == nil {
			return "none"
		}
		return harness.TextOr(l.Latest.Version, "null") + " " + harness.TextOr(l.Latest.Hash, "null") + " " + l.Latest.ObservedAt + " " +
			strconv.FormatBool(l.Latest.Deleted) + " " + l.Latest.Level
	}

	// Stale by hash: the verdict is the one at t (v2 published), latest is the newest event.
	stale := e.lineage(t, "stale-hash")
	assertVerdict(t, "stale-hash", stale, "stale", "hash_mismatch")
	assertValidity(t, "stale-hash", stale, "unknown", "no_index_signal")
	harness.Equal(t, "published", [2]string{harness.TextOr(stale.Published.Hash, ""), harness.TextOr(stale.Published.Version, "")}, [2]string{hash2, "v2"})
	harness.Equal(t, "latest of stale-hash", latest("stale-hash"), "v2 "+hash2+" "+observedAt("08:10:10")+" false content-hashes")
	// Deleted source: deleted with no version or hash. A pipeline delete carries no hash, so it is level versions-only.
	assertVerdict(t, "stale-delete", e.lineage(t, "stale-delete"), "stale", "source_deleted")
	harness.Equal(t, "latest of stale-delete", latest("stale-delete"), "null null "+observedAt("08:10:10")+" true versions-only")
	// Current at t and changed afterwards: the mark stays current, latest is the later state.
	changed := e.lineage(t, "current-changed-later")
	assertVerdict(t, "current-changed-later", changed, "current", "hash_match")
	harness.Equal(t, "published", [2]string{harness.TextOr(changed.Published.Hash, ""), harness.TextOr(changed.Published.Version, "")}, [2]string{hash1, "v1"})
	harness.Equal(t, "latest of current-changed-later", latest("current-changed-later"), "v2 "+hash2+" "+observedAt("08:20:10")+" false content-hashes")
	assertVerdict(t, "current-unchanged", e.lineage(t, "current-unchanged"), "current", "hash_match")
	harness.Equal(t, "latest of current-unchanged", latest("current-unchanged"), "v1 "+hash1+" "+observedAt("08:00:00")+" false content-hashes")
	// No observation of the source, or no source id: latest is null and the verdicts hold.
	assertVerdict(t, "never-observed", e.lineage(t, "never-observed"), "unknown", "source_not_observed")
	harness.Equal(t, "latest of never-observed", latest("never-observed"), "none")
	assertVerdict(t, "no-source-id", e.lineage(t, "no-source-id"), "unknown", "no_source_id")
	harness.Equal(t, "latest of no-source-id", latest("no-source-id"), "none")
	// Stale context counts the known items only: 2 stale of 4 known (the two unknown ones stay out).
	assertStaleContext(t, e.staleContext(t), 2, 4)
}

func (l *lineageSuite) unavailableNever0(t *testing.T) {
	e := newLineageEnv(t, l.s, "lineage-unknown")
	b := &lineageBuilder{}
	// The source reads signal comes from an observed source; the retrieved item names another one: not observed.
	e.ingest(t, b.ingestBody(src("corpus", "doc-other", "insert", "08:00:00", hash1, "")))
	e.retrieve(t, retrieval{label: "unobserved", t: "08:05:00", chunk: "chunk-x", sourceID: "doc-missing", sourceHash: hash1})
	harness.Equal(t, "reason", e.lineage(t, "unobserved").SourceReasonCode, "source_not_observed")
	metric := e.staleContext(t)
	harness.Equal(t, "metric", [4]any{metric.Status, metric.Numerator, metric.Denominator, metric.Ratio},
		[4]any{"unavailable", (*int)(nil), (*int)(nil), (*float64)(nil)})
	cov := harness.Deref(t, metric.Coverage, "coverage")
	harness.Equal(t, "coverage", [2]int{cov.Total, cov.Known}, [2]int{1, 0})

	e.requireUnavailable(t, "omissions", e.staleOmissions(t).Unavailable, true)
	status, count := e.staleSummary(t)
	harness.Equal(t, "summary", [2]any{status, count}, [2]any{"unavailable", (*int)(nil)})
	conversations := e.conversations(t)
	harness.Equal(t, "conversations", len(conversations), 1)
	e.requireUnavailable(t, "conversation", conversations[0].Unavailable, false)
	e.requireUnavailable(t, "turn", harness.TurnOf(t, e.s, e.cred, e.tenant, e.turns["unobserved"]).UnavailableOmissions, false)
}

// requireUnavailable fails unless the list holds stale_context with an unlockedBy that names the source reads. With
// only, the list holds nothing else.
func (e *lineageEnv) requireUnavailable(t *testing.T, what string, list []harness.UnavailableOmission, only bool) {
	t.Helper()
	if only {
		harness.Equal(t, what+": unavailable kinds", len(list), 1)
	}
	got := harness.Find(t, list, what+": stale_context", func(k harness.UnavailableOmission) bool { return k.Kind == "stale_context" })
	if by := harness.TextOr(got.UnlockedBy, ""); !strings.Contains(by, "source reads") {
		t.Errorf("%s: unlockedBy %q does not name the source reads", what, by)
	}
}
