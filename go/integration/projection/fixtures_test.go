//go:build integration

// Package projection tests the span rows that the server projects from the ledger: what they count for the reference
// fixtures, what a rebuild from the ledger reads again, the ingestion events and the turns of traces that have no step.
// Written from the API spec (go/openapi.json) and the reference figures of tests/fixtures/agent-traces/expected.json.
package projection

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

var fixtureNames = []string{"ctxobs", "ctxobs_sql", "ctxobs_unst"}

// referenceCounts are the counts of the reference views of one fixture.
type referenceCounts struct {
	Spans           int `json:"spans"`
	Turns           int `json:"turns"`
	ToolCalls       int `json:"tool_calls"`
	Conversations   int `json:"conversations"`
	RetrievedChunks int `json:"retrieved_chunks"`
	ToolCallsClient int `json:"tool_calls_client"`
	ToolCallsServer int `json:"tool_calls_server"`
}

// referenceUsage are the reference figures of the metrics and omissions of one fixture. A metric is a numerator and a
// denominator, or {unavailable: reason}; an omission is a count, or {unavailable: reason}.
type referenceUsage struct {
	Metrics        map[string]figure         `json:"metrics"`
	Omissions      map[string]figure         `json:"omissions"`
	ByConversation map[string]map[string]int `json:"byConversation"`
}

// figure is a number, or an unavailable reason, as expected.json writes it: {numerator, denominator} or a bare count
// or {unavailable}.
type figure struct {
	Numerator   *int
	Denominator *int
	Count       *int
	Unavailable string
}

func (f *figure) UnmarshalJSON(data []byte) error {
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

// reference is expected.json.
type reference struct {
	Counts map[string]referenceCounts
	Usage  map[string]referenceUsage
}

func readReference(t *testing.T) reference {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(harness.ReadRepoFile(t, "tests/fixtures/agent-traces/expected.json"), &raw); err != nil {
		t.Fatalf("expected.json: %v", err)
	}
	out := reference{Counts: map[string]referenceCounts{}}
	for _, name := range fixtureNames {
		var c referenceCounts
		if err := json.Unmarshal(raw[name], &c); err != nil {
			t.Fatalf("expected.json %s: %v", name, err)
		}
		out.Counts[name] = c
	}
	var usage map[string]json.RawMessage
	if err := json.Unmarshal(raw["usage"], &usage); err != nil {
		t.Fatalf("expected.json usage: %v", err)
	}
	out.Usage = map[string]referenceUsage{}
	for _, name := range fixtureNames {
		var u referenceUsage
		if err := json.Unmarshal(usage[name], &u); err != nil {
			t.Fatalf("expected.json usage %s: %v", name, err)
		}
		out.Usage[name] = u
	}
	return out
}

// environmentCounts are the counts of one environment, from the span rows and their child rows.
type environmentCounts struct {
	Conversations int `db:"conversations"`
	Turns         int `db:"turns"`
	ToolCalls     int `db:"tool_calls"`
	Client        int `db:"client"`
	Server        int `db:"server"`
	Items         int `db:"items"`
	ItemsWithC1   int `db:"items_with_c1"`
}

func countsOf(t *testing.T, tenant harness.Tenant) environmentCounts {
	t.Helper()
	return harness.One[environmentCounts](t, `
		select
		  (select count(distinct conversation_key) from span where environment_id = $1)::int as conversations,
		  (select count(distinct (trace_id, span_id)) from span where environment_id = $1 and turn_kind = 'agent')::int as turns,
		  (select count(distinct (trace_id, span_id)) from span where environment_id = $1 and tool_name is not null)::int as tool_calls,
		  (select count(distinct (trace_id, span_id)) from span where environment_id = $1 and tool_name is not null and tool_side = 'client')::int as client,
		  (select count(distinct (trace_id, span_id)) from span where environment_id = $1 and tool_name is not null and tool_side = 'server')::int as server,
		  (select count(*) from span_document where environment_id = $1 and kind = 'chunk')::int as items,
		  (select count(*) from span_document where environment_id = $1 and kind = 'chunk' and declared is not null)::int as items_with_c1`,
		tenant.EnvironmentID)
}

// metricRow, omissionKind and omissionRow are what the metrics, the omission summary and the omission list answer.
type (
	metricRow struct {
		ID          string  `json:"id"`
		Status      string  `json:"status"`
		Numerator   *int    `json:"numerator"`
		Denominator *int    `json:"denominator"`
		Reason      *string `json:"reason"`
	}
	omissionKind struct {
		Kind   string  `json:"kind"`
		Status string  `json:"status"`
		Count  *int    `json:"count"`
		Reason *string `json:"reason"`
	}
	omissionRow struct {
		Kind            string  `json:"kind"`
		ConversationRef *string `json:"conversationRef"`
	}
)

// fixtureSuite holds the three fixtures, ingested once, and the server.
type fixtureSuite struct {
	s       *harness.Server
	want    reference
	tenants map[string]harness.Tenant
}

func TestSpanReadParity(t *testing.T) {
	f := &fixtureSuite{s: harness.StartServer(t), want: readReference(t), tenants: map[string]harness.Tenant{}}
	for _, name := range fixtureNames {
		f.tenants[name] = harness.IngestFixture(t, f.s, name, harness.IngestOptions{})
	}
	t.Run("span read model parity with the reference views (POST /v1/traces)", func(t *testing.T) {
		for _, name := range fixtureNames {
			t.Run(name+": ledger, conversations, turns and retrieved items match the reference", func(t *testing.T) { f.ledger(t, name) })
			t.Run(name+": retrievals with ids to turns rebuilt and the omissions match the reference (HTTP API, signed-in user)",
				func(t *testing.T) { f.usage(t, name) })
			t.Run(name+": tool calls by side match the reference", func(t *testing.T) { f.sides(t, name) })
		}
	})
}

func (f *fixtureSuite) ledger(t *testing.T, name string) {
	want, tenant := f.want.Counts[name], f.tenants[name]
	// The ledger holds the spans of the conversations. The corpus holds no `index.change` or `source.version` spans.
	ledger := harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1 and kind = 'span'`, tenant.EnvironmentID)
	harness.Equal(t, "spans in the ledger", ledger, want.Spans)
	got := countsOf(t, tenant)
	harness.Equal(t, "conversations", got.Conversations, want.Conversations)
	// Turns that come from an `agent.turn` span are exactly the reference turns.
	harness.Equal(t, "turns", got.Turns, want.Turns)
	harness.Equal(t, "retrieved items", got.Items, want.RetrievedChunks)
	harness.Equal(t, "items with a declared hash", got.ItemsWithC1 > 0, want.RetrievedChunks > 0)
}

func (f *fixtureSuite) sides(t *testing.T, name string) {
	want, got := f.want.Counts[name], countsOf(t, f.tenants[name])
	harness.Equal(t, "tool calls", [3]int{got.ToolCalls, got.Client, got.Server}, [3]int{want.ToolCalls, want.ToolCallsClient, want.ToolCallsServer})
}

// stale context is computed at read time from the pipeline spans: ctxobs carries `ingest.parse` spans (source reads) and
// its 71 retrieved items all have a known source state, none stale; the other fixtures carry no source reads, so stale
// context is unavailable and says what unlocks it.
func (f *fixtureSuite) usage(t *testing.T, name string) {
	tenant, usage := f.tenants[name], f.want.Usage[name]
	cred := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	base := "/api/v1/environments/" + tenant.EnvironmentID
	f.metrics(t, name, cred, base, usage.Metrics)
	f.omissions(t, name, cred, base, usage.Omissions)
	// Per conversation: the omissions of the list, grouped by the conversation key.
	want := map[string]map[string]int{}
	for key, kinds := range usage.ByConversation {
		for kind, n := range kinds {
			if kind == "stale_context" {
				continue
			}
			if want[key] == nil {
				want[key] = map[string]int{}
			}
			want[key][kind] = n
		}
	}
	harness.Equal(t, "omissions per conversation", f.omissionsByConversation(t, cred, base), want)
}

// metrics checks every metric of the reference against the metrics of the environment.
func (f *fixtureSuite) metrics(t *testing.T, name string, cred harness.Credential, base string, want map[string]figure) {
	t.Helper()
	metrics := harness.OK[struct{ Metrics []metricRow }](t, harness.Get(t, f.s, cred, base+"/metrics?"+harness.Window)).Metrics
	for id, metric := range want {
		got := metricRow{ID: id}
		if i := indexOf(metrics, func(m metricRow) bool { return m.ID == id }); i >= 0 {
			got = metrics[i]
		}
		switch {
		case id == "stale-context" && name == "ctxobs":
			harness.Equal(t, id, [3]any{got.Status, got.Numerator, got.Denominator}, [3]any{"available", new(0), new(71)})
		case id == "stale-context":
			harness.Equal(t, id, [2]any{got.Status, got.Numerator}, [2]any{"unavailable", (*int)(nil)})
			requireContains(t, id, got.Reason, "Source reads")
		case metric.Unavailable != "":
			harness.Equal(t, id, got.Status, "unavailable")
			requireContains(t, id, got.Reason, metric.Unavailable)
		default:
			harness.Equal(t, id, [2]any{got.Numerator, got.Denominator}, [2]any{metric.Numerator, metric.Denominator})
		}
	}
}

// omissions checks every kind of the reference against the omission summary of the environment.
func (f *fixtureSuite) omissions(t *testing.T, name string, cred harness.Credential, base string, want map[string]figure) {
	t.Helper()
	summary := harness.OK[struct{ Kinds []omissionKind }](t, harness.Get(t, f.s, cred, base+"/omissions/summary?"+harness.Window)).Kinds
	for kind, count := range want {
		var got omissionKind
		if i := indexOf(summary, func(k omissionKind) bool { return k.Kind == kind }); i >= 0 {
			got = summary[i]
		}
		switch {
		case kind == "stale_context" && name == "ctxobs":
			harness.Equal(t, kind, [2]any{got.Status, got.Count}, [2]any{"available", new(0)})
		case kind == "stale_context":
			harness.Equal(t, kind, [2]any{got.Status, got.Count}, [2]any{"unavailable", (*int)(nil)})
			requireContains(t, kind, got.Reason, "Source reads")
		case count.Count != nil:
			harness.Equal(t, kind, [2]any{got.Status, got.Count}, [2]any{"available", count.Count})
		default:
			harness.Equal(t, kind, [2]any{got.Status, got.Count}, [2]any{"unavailable", (*int)(nil)})
			requireContains(t, kind, got.Reason, count.Unavailable)
		}
	}
}

func indexOf[T any](items []T, match func(T) bool) int {
	for i, item := range items {
		if match(item) {
			return i
		}
	}
	return -1
}

// requireContains fails the test unless the reason holds the text.
func requireContains(t *testing.T, what string, reason *string, text string) {
	t.Helper()
	if reason == nil || !strings.Contains(*reason, text) {
		t.Errorf("%s: reason %v does not mention %q", what, reason, text)
	}
}

// omissionsByConversation counts the omissions of the list per conversation key and kind.
func (f *fixtureSuite) omissionsByConversation(t *testing.T, cred harness.Credential, base string) map[string]map[string]int {
	t.Helper()
	conversations := harness.OK[struct{ Items []struct{ Ref, Key string } }](t,
		harness.Get(t, f.s, cred, base+"/conversations?"+harness.Window+"&limit=100"))
	keyOf := map[string]string{}
	for _, c := range conversations.Items {
		keyOf[c.Ref] = c.Key
	}
	out := map[string]map[string]int{}
	cursor := ""
	for {
		path := base + "/omissions?" + harness.Window + "&limit=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		page := harness.OK[struct {
			Items      []omissionRow
			NextCursor *string
		}](t, harness.Get(t, f.s, cred, path))
		countOmissions(t, out, keyOf, page.Items)
		if page.NextCursor == nil {
			return out
		}
		cursor = *page.NextCursor
	}
}

// countOmissions adds the omissions to the counts per conversation key and kind.
func countOmissions(t *testing.T, out map[string]map[string]int, keyOf map[string]string, items []omissionRow) {
	t.Helper()
	for _, o := range items {
		ref := ""
		if o.ConversationRef != nil {
			ref = *o.ConversationRef
		}
		key, ok := keyOf[ref]
		if !ok {
			t.Fatalf("omission without conversation: %+v", o)
		}
		if out[key] == nil {
			out[key] = map[string]int{}
		}
		out[key][o.Kind]++
	}
}
