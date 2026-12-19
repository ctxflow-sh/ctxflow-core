package harness

import (
	"encoding/json"
	"strings"
	"testing"
)

// AgentTraceFixtures are the names of the agent-traces fixtures (tests/fixtures/agent-traces), one environment each.
var AgentTraceFixtures = []string{"ctxobs", "ctxobs_sql", "ctxobs_unst"}

// FixtureCounts are the reference counts of one agent-traces fixture.
type FixtureCounts struct {
	Spans           int `json:"spans"`
	Turns           int `json:"turns"`
	ToolCalls       int `json:"tool_calls"`
	Conversations   int `json:"conversations"`
	RetrievedChunks int `json:"retrieved_chunks"`
	ToolCallsClient int `json:"tool_calls_client"`
	ToolCallsServer int `json:"tool_calls_server"`
}

// Figure is a reference figure as expected.json writes it: {numerator, denominator}, a bare count, or {unavailable}
// with a substring of the reason.
type Figure struct {
	Numerator   *int
	Denominator *int
	Count       *int
	Unavailable string
}

// UnmarshalJSON reads a number or an object.
func (f *Figure) UnmarshalJSON(data []byte) error {
	var count int
	if json.Unmarshal(data, &count) == nil {
		f.Count = &count
		return nil
	}
	var object struct {
		Numerator   *int   `json:"numerator"`
		Denominator *int   `json:"denominator"`
		Unavailable string `json:"unavailable"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	f.Numerator, f.Denominator, f.Unavailable = object.Numerator, object.Denominator, object.Unavailable
	return nil
}

// FixtureUsage is the reference of the metrics and omissions of one fixture, and of the omissions per conversation key
// and kind.
type FixtureUsage struct {
	Metrics        map[string]Figure         `json:"metrics"`
	Omissions      map[string]Figure         `json:"omissions"`
	ByConversation map[string]map[string]int `json:"byConversation"`
}

// FixtureReference is tests/fixtures/agent-traces/expected.json: the counts and the usage of each fixture by name.
type FixtureReference struct {
	Counts map[string]FixtureCounts
	Usage  map[string]FixtureUsage
}

// ReadFixtureReference reads expected.json (its "usage" section also holds notes, which are skipped).
func ReadFixtureReference(t testing.TB) FixtureReference {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(ReadRepoFile(t, "tests/fixtures/agent-traces/expected.json"), &raw); err != nil {
		t.Fatalf("expected.json: %v", err)
	}
	var usage map[string]json.RawMessage
	if err := json.Unmarshal(raw["usage"], &usage); err != nil {
		t.Fatalf("expected.json usage: %v", err)
	}
	out := FixtureReference{Counts: map[string]FixtureCounts{}, Usage: map[string]FixtureUsage{}}
	for _, name := range AgentTraceFixtures {
		var c FixtureCounts
		var u FixtureUsage
		if err := json.Unmarshal(raw[name], &c); err != nil {
			t.Fatalf("expected.json %s: %v", name, err)
		}
		if err := json.Unmarshal(usage[name], &u); err != nil {
			t.Fatalf("expected.json usage %s: %v", name, err)
		}
		out.Counts[name], out.Usage[name] = c, u
	}
	return out
}

// staleContextKnown is the number of retrieved items of ctxobs, the only fixture with source reads: all are current.
const staleContextKnown = 71

type (
	metricRow struct {
		ID          string  `json:"id"`
		Status      string  `json:"status"`
		Numerator   *int    `json:"numerator"`
		Denominator *int    `json:"denominator"`
		Reason      *string `json:"reason"`
	}
	omissionKindRow struct {
		Kind   string  `json:"kind"`
		Status string  `json:"status"`
		Count  *int    `json:"count"`
		Reason *string `json:"reason"`
	}
	omissionRow struct {
		Kind            string  `json:"kind"`
		ConversationRef *string `json:"conversationRef"`
	}
	conversationRow struct {
		Ref string `json:"ref"`
		Key string `json:"key"`
	}
)

// AssertFixtureUsage checks the read API of the environment at base (/api/v1/environments/<id>) for the fixture name
// against its reference: every metric, every omission kind of the summary, and the omissions per conversation key
// (stale_context is out of scope there). Stale context is computed from source reads: ctxobs carries them (all its 71
// retrieved items are current, none stale); the other fixtures do not, so it is unavailable and says "Source reads".
func AssertFixtureUsage(t testing.TB, s *Server, cred Credential, base, name string, want FixtureUsage) {
	t.Helper()
	metrics := OK[struct{ Metrics []metricRow }](t, Get(t, s, cred, base+"/metrics?"+Window)).Metrics
	for id, figure := range want.Metrics {
		assertMetric(t, name, Find(t, metrics, "metric "+id, func(m metricRow) bool { return m.ID == id }), figure)
	}
	kinds := OK[struct{ Kinds []omissionKindRow }](t, Get(t, s, cred, base+"/omissions/summary?"+Window)).Kinds
	for kind, figure := range want.Omissions {
		assertOmissionKind(t, name, Find(t, kinds, "omission kind "+kind, func(k omissionKindRow) bool { return k.Kind == kind }), figure)
	}
	Equal(t, name+" omissions per conversation", OmissionsByConversation(t, s, cred, base), withoutStaleContext(want.ByConversation))
}

func assertMetric(t testing.TB, fixture string, got metricRow, want Figure) {
	t.Helper()
	what := fixture + " metric " + got.ID
	switch {
	case got.ID == "stale-context" && fixture == "ctxobs":
		Equal(t, what, [3]any{got.Status, got.Numerator, got.Denominator}, [3]any{"available", new(0), new(staleContextKnown)})
	case got.ID == "stale-context":
		Equal(t, what, [2]any{got.Status, got.Numerator}, [2]any{"unavailable", (*int)(nil)})
		requireReason(t, what, got.Reason, "Source reads")
	case want.Unavailable != "":
		Equal(t, what, got.Status, "unavailable")
		requireReason(t, what, got.Reason, want.Unavailable)
	default:
		Equal(t, what, [2]any{got.Numerator, got.Denominator}, [2]any{want.Numerator, want.Denominator})
	}
}

func assertOmissionKind(t testing.TB, fixture string, got omissionKindRow, want Figure) {
	t.Helper()
	what := fixture + " omission " + got.Kind
	switch {
	case got.Kind == "stale_context" && fixture == "ctxobs":
		Equal(t, what, [2]any{got.Status, got.Count}, [2]any{"available", new(0)})
	case got.Kind == "stale_context":
		Equal(t, what, [2]any{got.Status, got.Count}, [2]any{"unavailable", (*int)(nil)})
		requireReason(t, what, got.Reason, "Source reads")
	case want.Count != nil:
		Equal(t, what, [2]any{got.Status, got.Count}, [2]any{"available", want.Count})
	default:
		Equal(t, what, [2]any{got.Status, got.Count}, [2]any{"unavailable", (*int)(nil)})
		requireReason(t, what, got.Reason, want.Unavailable)
	}
}

// requireReason fails the test unless the reason holds the text.
func requireReason(t testing.TB, what string, reason *string, text string) {
	t.Helper()
	if reason == nil || !strings.Contains(*reason, text) {
		t.Errorf("%s: reason %v does not mention %q", what, reason, text)
	}
}

// withoutStaleContext drops the stale_context kind, and the conversations left with no kind.
func withoutStaleContext(byConversation map[string]map[string]int) map[string]map[string]int {
	kept := map[string]map[string]int{}
	for key, kinds := range byConversation {
		for kind, count := range kinds {
			if kind == "stale_context" {
				continue
			}
			if kept[key] == nil {
				kept[key] = map[string]int{}
			}
			kept[key][kind] = count
		}
	}
	return kept
}

// OmissionsByConversation counts the omissions of the environment at base (/api/v1/environments/<id>) per conversation
// key and kind, from every page of the omissions list. An omission of an unknown conversation fails the test.
func OmissionsByConversation(t testing.TB, s *Server, cred Credential, base string) map[string]map[string]int {
	t.Helper()
	keyOf := map[string]string{}
	for _, c := range Paged[conversationRow](t, s, cred, base+"/conversations?"+Window+"&limit=100") {
		keyOf[c.Ref] = c.Key
	}
	counts := map[string]map[string]int{}
	for _, o := range Paged[omissionRow](t, s, cred, base+"/omissions?"+Window+"&limit=100") {
		key, known := keyOf[Deref(t, o.ConversationRef, "omission conversation")]
		if !known {
			t.Fatalf("omission of the conversation %q, which the list of conversations lacks", *o.ConversationRef)
		}
		if counts[key] == nil {
			counts[key] = map[string]int{}
		}
		counts[key][o.Kind]++
	}
	return counts
}
