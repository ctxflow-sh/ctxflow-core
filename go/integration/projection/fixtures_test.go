//go:build integration

// Package projection tests the span rows that the server projects from the ledger: what they count for the reference
// fixtures, what a rebuild from the ledger reads again, the ingestion events and the turns of traces that have no step.
// Written from the API spec (go/openapi.json) and the reference figures of tests/fixtures/agent-traces/expected.json.
package projection

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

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

// fixtureSuite holds the three fixtures, ingested once, and the server.
type fixtureSuite struct {
	s       *harness.Server
	want    harness.FixtureReference
	tenants map[string]harness.Tenant
}

func TestSpanReadParity(t *testing.T) {
	f := &fixtureSuite{s: harness.StartServer(t), want: harness.ReadFixtureReference(t), tenants: map[string]harness.Tenant{}}
	for _, name := range harness.AgentTraceFixtures {
		f.tenants[name] = harness.IngestFixture(t, f.s, name, harness.IngestOptions{})
	}
	t.Run("span read model parity with the reference views (POST /v1/traces)", func(t *testing.T) {
		for _, name := range harness.AgentTraceFixtures {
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

// usage checks the read API against the reference: the metrics, the omissions and the omissions per conversation. Stale
// context is computed at read time from the pipeline spans (see harness.AssertFixtureUsage).
func (f *fixtureSuite) usage(t *testing.T, name string) {
	tenant := f.tenants[name]
	harness.AssertFixtureUsage(t, f.s, harness.OwnerCredential(t, tenant), "/api/v1/environments/"+tenant.EnvironmentID, name, f.want.Usage[name])
}
