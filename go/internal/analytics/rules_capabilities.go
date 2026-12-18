package analytics

import (
	"encoding/json"
	"regexp"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	stoppedAfterDays = 7
	dayMs            = int64(24 * 60 * 60 * 1000)
	ignoredDays      = 7
	ignoredTopKeys   = 10
)

// capSpec is a signal of the catalog S1 to S11: S7, S8 and S11 are never recorded by this version.
type capSpec struct {
	id         Signal
	name       string
	unlockedBy string
	collected  bool
}

// capSignals is the catalog of the signals in order (the twin of SIGNAL_CATALOG).
var capSignals = []capSpec{
	{S1, signalCatalog[S1].name, signalCatalog[S1].unlockedBy, true},
	{S2, signalCatalog[S2].name, signalCatalog[S2].unlockedBy, true},
	{S3, signalCatalog[S3].name, signalCatalog[S3].unlockedBy, true},
	{S4, signalCatalog[S4].name, signalCatalog[S4].unlockedBy, true},
	{S5, signalCatalog[S5].name, signalCatalog[S5].unlockedBy, true},
	{S6, signalCatalog[S6].name, signalCatalog[S6].unlockedBy, true},
	{"S7", "Usage", "Not collected by this version: the context-usage judgement was removed, and ctxflow.usage spans are accepted and ignored", false},
	{"S8", "Ingestion", "Not collected by this version as a signal of its own: the ingest.* spans of the ctxflow SDK count as index writes and source reads", false},
	{S9, signalCatalog[S9].name, signalCatalog[S9].unlockedBy, true},
	{S10, signalCatalog[S10].name, signalCatalog[S10].unlockedBy, true},
	{"S11", "Target system", "Not collected by this version: there is no target-system connector", false},
}

// unlockSpec is a metric, an omission kind or a view and the signals it needs.
type unlockSpec struct {
	kind, id, label string
	requires        []Signal
}

// unlockCatalog is the metrics, omission kinds and views in the order unlocks are listed.
var unlockCatalog = []unlockSpec{
	{"metric", "M3", "Retrievals with IDs", nil},
	{"metric", "M4", "Tool calls linked", []Signal{S2, S3}},
	{"metric", "M5", "Turns rebuilt", []Signal{S1, S3}},
	{"metric", "C6", "Stale context", []Signal{S4, S10}},
	{"omission", "no_retrieval", "Turn without retrieval", []Signal{S1, S3}},
	{"omission", "tool_failed", "Tool call failed", []Signal{S3}},
	{"omission", "retrieval_failed", "Retrieval failed", []Signal{S1}},
	{"omission", "stale_context", "Retrieved context from a stale source", []Signal{S4, S10}},
	{"view", "index-health", "Index health", []Signal{S9}},
	{"view", "sources", "Source freshness", []Signal{S10}},
	{"view", "never-retrieved", "Never retrieved", []Signal{S4, S9}},
	{"view", "delivered", "Context delivered", []Signal{S4}},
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
		for _, r := range u.requires {
			if r == s {
				out = append(out, SignalUnlock{Kind: u.kind, ID: u.id, Label: u.label})
				break
			}
		}
	}
	return out
}

// seenOf is a signal the environment has: when it was first and last seen.
type seenOf struct{ first, last *time.Time }

// buildSignals is S1 to S11 with their state (a pure function of the signals seen).
func buildSignals(seen map[Signal]seenOf) []SignalCapability {
	turnsLast := seen[S1].last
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
			StoppedDaysAgo: days, EmitsOnChange: spec.id == S9 || spec.id == S10, Unlocks: unlocksOf(spec.id),
		}
		if present {
			c.FirstSeen, c.LastSeen = isoOf(row.first), isoOf(row.last)
		} else {
			c.UnlockedBy = strp(spec.unlockedBy)
		}
		if state != "active" && spec.collected {
			c.DocsPath = signalGuidePath(spec.id)
		}
		out = append(out, c)
	}
	return out
}

// stoppedDays is the whole days a signal S2 to S6 has been silent while turns keep arriving, when over 7; else nil.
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
	return s == S2 || s == S3 || s == S4 || s == S5 || s == S6
}

// buildDerived is calls, record reads and record writes.
func buildDerived(calls, reads, writes derivedSeen) []DerivedCapability {
	seen := []derivedSeen{calls, reads, writes}
	out := make([]DerivedCapability, 0, len(derivedCatalog))
	for i, d := range derivedCatalog {
		c := DerivedCapability{ID: d.id, Name: d.name, Side: d.side, Present: seen[i].Present, LastSeen: isoOf(seen[i].Last)}
		if !seen[i].Present {
			c.UnlockedBy = strp(d.unlockedBy)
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
	for _, reason := range []string{"unknown_key", "over_limit"} {
		r, ok := bucket[reason]
		if !ok {
			continue
		}
		if reason == "unknown_key" {
			out.ByReason.UnknownKey += r.Count
		} else {
			out.ByReason.OverLimit += r.Count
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
	out.Total = out.ByReason.UnknownKey + out.ByReason.OverLimit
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
		out.LastSeen = strp(wire.ISO(written))
	}
	return out
}
