package analytics

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	stoppedAfterDays = 7
	dayMs            = int64(24 * 60 * 60 * 1000)
	ignoredDays      = 7
	ignoredTopKeys   = 10
)

// capSpec is a signal of the catalog. Usage, ingestion and target system are never recorded by this version.
type capSpec struct {
	id         Signal
	name       string
	unlockedBy string
	collected  bool
}

// capSignals is the catalog of the signals in order.
var capSignals = []capSpec{
	{SignalAgentTurns, signalCatalog[SignalAgentTurns].name, signalCatalog[SignalAgentTurns].unlockedBy, true},
	{SignalIdentity, signalCatalog[SignalIdentity].name, signalCatalog[SignalIdentity].unlockedBy, true},
	{SignalTools, signalCatalog[SignalTools].name, signalCatalog[SignalTools].unlockedBy, true},
	{SignalRetrievalIDs, signalCatalog[SignalRetrievalIDs].name, signalCatalog[SignalRetrievalIDs].unlockedBy, true},
	{SignalItemMetadata, signalCatalog[SignalItemMetadata].name, signalCatalog[SignalItemMetadata].unlockedBy, true},
	{SignalItemHash, signalCatalog[SignalItemHash].name, signalCatalog[SignalItemHash].unlockedBy, true},
	{SignalUsage, "Usage", "Not collected by this version: the context-usage judgement was removed, and ctxflow.usage spans are accepted and ignored", false},
	{SignalIngestion, "Ingestion", "Not collected by this version as a signal of its own: the ingest.* spans of the ctxflow SDK count as index writes and source reads", false},
	{SignalIndexWrites, signalCatalog[SignalIndexWrites].name, signalCatalog[SignalIndexWrites].unlockedBy, true},
	{SignalSourceReads, signalCatalog[SignalSourceReads].name, signalCatalog[SignalSourceReads].unlockedBy, true},
	{SignalTargetSystem, "Target system", "Not collected by this version: there is no target-system connector", false},
}

// computedSignals are the signals this version collects, in the order of capSignals.
var computedSignals = slicesx.Map(
	slicesx.Filter(capSignals, func(c capSpec) bool { return c.collected }),
	func(c capSpec) Signal { return c.id },
)

// unlockSpec is a metric, an omission kind or a view and the signals it needs.
type unlockSpec struct {
	kind, id, label string
	requires        []Signal
}

// unlockCatalog is the metrics, omission kinds and views in the order unlocks are listed.
var unlockCatalog = []unlockSpec{
	{"metric", metricRetrievalsWithIDs, "Retrievals with IDs", nil},
	{"metric", metricToolCallsLinked, "Tool calls linked", []Signal{SignalIdentity, SignalTools}},
	{"metric", metricTurnsRebuilt, "Turns rebuilt", []Signal{SignalAgentTurns, SignalTools}},
	{"metric", metricStaleContext, "Stale context", []Signal{SignalRetrievalIDs, SignalSourceReads}},
	{"omission", "no_retrieval", "Turn without retrieval", []Signal{SignalAgentTurns, SignalTools}},
	{"omission", "tool_failed", "Tool call failed", []Signal{SignalTools}},
	{"omission", "retrieval_failed", "Retrieval failed", []Signal{SignalAgentTurns}},
	{"omission", "stale_context", "Retrieved context from a stale source", []Signal{SignalRetrievalIDs, SignalSourceReads}},
	{"view", "index-health", "Index health", []Signal{SignalIndexWrites}},
	{"view", "sources", "Source freshness", []Signal{SignalSourceReads}},
	{"view", "never-retrieved", "Never retrieved", []Signal{SignalRetrievalIDs, SignalIndexWrites}},
	{"view", "delivered", "Context delivered", []Signal{SignalRetrievalIDs}},
}

type derivedSpec struct {
	id, side, name, unlockedBy string
}

var derivedCatalog = []derivedSpec{
	{"calls", "agent", "Calls (HTTP, DB, MCP)", "HTTP, database or MCP spans on the agent (OTel client and server spans with http.request.method, db.system.name or an MCP method)"},
	{"record_reads", "agent", "Record reads", "Tool spans that return records: a retriever or tool span with ctxflow.data.source and the record ids"},
	{"record_writes", "ingestion", "Record writes", "data.write spans of the ctxflow SDK (ctxflow.data.source and the record ids written); they come from the pipeline that writes the data"},
}

// unlocksOf is what a signal enables, from the catalogs.
func unlocksOf(s Signal) []SignalUnlock {
	out := []SignalUnlock{}
	for _, u := range unlockCatalog {
		if slices.Contains(u.requires, s) {
			out = append(out, SignalUnlock{Kind: u.kind, ID: u.id, Label: u.label})
		}
	}
	return out
}

// seenOf is a signal the environment has: when it was first and last seen.
type seenOf struct{ first, last *time.Time }

// buildSignals is every signal of the catalog with its state (a pure function of the signals seen).
func buildSignals(seen map[Signal]seenOf) []SignalCapability {
	turnsLast := seen[SignalAgentTurns].last
	out := make([]SignalCapability, 0, len(capSignals))
	for _, spec := range capSignals {
		row, present := seen[spec.id]
		var days *int
		if present {
			days = stoppedDays(spec.id, row.last, turnsLast)
		}
		state := "active"
		switch {
		case !spec.collected:
			state = "not_collected"
		case !present:
			state = "never_seen"
		case days != nil:
			state = "stopped"
		}
		c := SignalCapability{
			Signal: string(spec.id), Name: spec.name, Present: present, Collected: spec.collected, State: state,
			StoppedDaysAgo: days, EmitsOnChange: spec.id == SignalIndexWrites || spec.id == SignalSourceReads, Unlocks: unlocksOf(spec.id),
		}
		if present {
			c.FirstSeen, c.LastSeen = wire.ISOPtr(row.first), wire.ISOPtr(row.last)
		} else {
			c.UnlockedBy = new(spec.unlockedBy)
		}
		if state != "active" && spec.collected {
			c.DocsPath = signalGuidePath(spec.id)
		}
		out = append(out, c)
	}
	return out
}

// stoppedDays is the whole days an agent-side signal has been silent while turns keep arriving, when over 7; else nil.
func stoppedDays(s Signal, last, turnsLast *time.Time) *int {
	if !stoppable(s) || last == nil || turnsLast == nil {
		return nil
	}
	silent := turnsLast.UnixMilli() - last.UnixMilli()
	if silent <= stoppedAfterDays*dayMs {
		return nil
	}
	d := int(silent / dayMs)
	return &d
}

func stoppable(s Signal) bool {
	return s == SignalIdentity || s == SignalTools || s == SignalRetrievalIDs || s == SignalItemMetadata || s == SignalItemHash
}

// buildDerived is calls, record reads and record writes.
func buildDerived(calls, reads, writes derivedSeen) []DerivedCapability {
	seen := []derivedSeen{calls, reads, writes}
	out := make([]DerivedCapability, 0, len(derivedCatalog))
	for i, d := range derivedCatalog {
		c := DerivedCapability{ID: d.id, Name: d.name, Side: d.side, Present: seen[i].Present, LastSeen: wire.ISOPtr(seen[i].Last)}
		if !seen[i].Present {
			c.UnlockedBy = new(d.unlockedBy)
		}
		out = append(out, c)
	}
	return out
}

type storedReason struct {
	Count int            `json:"count"`
	Keys  map[string]int `json:"keys"`
}

type storedIgnored struct {
	WrittenAt string                             `json:"writtenAt"`
	Days      map[string]map[string]storedReason `json:"days"`
}

var dayShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

type ignoredKey struct{ reason, key string }

// addIgnoredDay adds the counts of one stored day to the summary being built.
func addIgnoredDay(out *IgnoredAttributesSummary, counts map[ignoredKey]int, bucket map[string]storedReason) {
	for _, reason := range []string{"unknown_key", "over_limit", "unusable_evaluation"} {
		r, ok := bucket[reason]
		if !ok {
			continue
		}
		switch reason {
		case "unknown_key":
			out.ByReason.UnknownKey += r.Count
		case "over_limit":
			out.ByReason.OverLimit += r.Count
		default:
			out.ByReason.UnusableEvaluation += r.Count
		}
		for key, n := range r.Keys {
			counts[ignoredKey{reason, key}] += n
		}
	}
}

// summarizeIgnored is what the stored value says about the 7 days that end at `now`; a malformed value gives none.
func summarizeIgnored(raw []byte, now time.Time) IgnoredAttributesSummary {
	out := IgnoredAttributesSummary{TopKeys: []IgnoredAttributeKey{}}
	var st storedIgnored
	if len(raw) == 0 || json.Unmarshal(raw, &st) != nil || st.WrittenAt == "" {
		return out
	}
	written, err := time.Parse(time.RFC3339, st.WrittenAt)
	if err != nil {
		return out
	}
	since := now.UTC().Add(-(ignoredDays - 1) * 24 * time.Hour).Format("2006-01-02")
	counts := map[ignoredKey]int{}
	for day, bucket := range st.Days {
		if dayShape.MatchString(day) && day >= since {
			addIgnoredDay(&out, counts, bucket)
		}
	}
	out.Total = out.ByReason.UnknownKey + out.ByReason.OverLimit + out.ByReason.UnusableEvaluation
	for id, n := range counts {
		out.TopKeys = append(out.TopKeys, IgnoredAttributeKey{Key: id.key, Reason: id.reason, Count: n})
	}
	sort.Slice(out.TopKeys, func(i, j int) bool {
		a, b := out.TopKeys[i], out.TopKeys[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.Reason < b.Reason
	})
	if len(out.TopKeys) > ignoredTopKeys {
		out.TopKeys = out.TopKeys[:ignoredTopKeys]
	}
	if out.Total > 0 {
		out.LastSeen = new(wire.ISO(written))
	}
	return out
}
