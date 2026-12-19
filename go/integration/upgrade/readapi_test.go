//go:build upgrade

package upgrade

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// conversationBody is the part of a conversation summary of the read API that the test reads.
type conversationBody struct {
	Ref string `json:"ref"`
	Key string `json:"key"`
}

// metricResult is a metric of GET /environments/{id}/metrics.
type metricResult struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	Numerator   *int    `json:"numerator"`
	Denominator *int    `json:"denominator"`
	Reason      *string `json:"reason"`
}

// omissionKind is a kind of GET /environments/{id}/omissions/summary.
type omissionKind struct {
	Kind   string  `json:"kind"`
	Status string  `json:"status"`
	Count  *int    `json:"count"`
	Reason *string `json:"reason"`
}

// omissionItem is an omission of the list: the conversation it belongs to and its kind.
type omissionItem struct {
	ConversationRef *string `json:"conversationRef"`
	Kind            string  `json:"kind"`
}

// staleContextKnown is the number of retrieved items of ctxobs, the only fixture with source reads: all are current, none stale.
const staleContextKnown = 71

// reader reads the new server as the signed-in user.
func (u *upgrade) reader() (*harness.Server, harness.Credential) {
	return u.current.server(), harness.Credential{Cookie: u.cookie}
}

// listAll is every item of a paged list of the read API of an environment.
func listAll[T any](t *testing.T, u *upgrade, path string) []T {
	t.Helper()
	srv, cred := u.reader()
	return harness.Paged[T](t, srv, cred, path)
}

// readAPIMatches checks the read API of the environment of fixture name against the reference of expected.json: the
// conversations, the turns, the tool calls and retrieved chunks in the tables, the metrics and the omissions.
func (u *upgrade) readAPIMatches(t *testing.T, name string) {
	want := u.expected.Fixtures[name]
	env := u.envs[name]
	base := envPath(env.id)

	conversations := listAll[conversationBody](t, u, base+"/conversations?"+harness.Window+"&limit=100")
	harness.Equal(t, "conversations", len(conversations), want.Conversations)
	turns := 0
	for _, c := range conversations {
		turns += len(listAll[struct{}](t, u, fmt.Sprintf("%s/conversations/%s/turns?limit=100", base, c.Ref)))
	}
	harness.Equal(t, "turns", turns, want.Turns)

	// Tool calls and retrieved chunks as the span-read integration test counts them: from the rows of span.
	row := strings.TrimSpace(u.stack.psql(t, fmt.Sprintf(`select
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null),
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null and tool_side = 'client'),
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null and tool_side = 'server'),
		 (select count(*) from span_document where environment_id = '%[1]s' and kind = 'chunk'),
		 (select count(*) from span_document where environment_id = '%[1]s' and kind = 'chunk' and declared is not null)`, env.id)))
	var calls, client, server, chunks, declared int
	if _, err := fmt.Sscanf(row, "%d|%d|%d|%d|%d", &calls, &client, &server, &chunks, &declared); err != nil {
		t.Fatalf("counts of the span tables: %q: %v", row, err)
	}
	harness.Equal(t, "tool calls, client, server, retrieved chunks", []int{calls, client, server, chunks},
		[]int{want.ToolCalls, want.ToolCallsClient, want.ToolCallsServer, want.RetrievedChunks})
	harness.Equal(t, "chunks with a declared id exist", declared > 0, want.RetrievedChunks > 0)

	u.expectUsage(t, base, name)
}

// expectUsage checks the retrievals with ids, turns rebuilt and stale context metrics and the omission counts of
// fixture name, as the span-read integration test checks them.
func (u *upgrade) expectUsage(t *testing.T, base, name string) {
	t.Helper()
	srv, cred := u.reader()
	usage := u.expected.Usage[name]
	metrics := harness.OK[struct {
		Metrics []metricResult `json:"metrics"`
	}](t, harness.Get(t, srv, cred, base+"/metrics?"+harness.Window))
	for id, want := range usage.Metrics {
		got := harness.Find(t, metrics.Metrics, "metric "+id, func(m metricResult) bool { return m.ID == id })
		checkMetric(t, name, got, want)
	}
	summary := harness.OK[struct {
		Kinds []omissionKind `json:"kinds"`
	}](t, harness.Get(t, srv, cred, base+"/omissions/summary?"+harness.Window))
	for kind, want := range usage.Omissions {
		got := harness.Find(t, summary.Kinds, "omission kind "+kind, func(k omissionKind) bool { return k.Kind == kind })
		checkOmissionKind(t, name, got, want)
	}

	// Per conversation: the omissions of the list, grouped by the conversation key (stale_context is out of scope here).
	harness.Equal(t, "omissions per conversation", u.omissionsByConversation(t, base), withoutStaleContext(usage.ByConversation))
}

// checkMetric compares a metric with its reference. Only ctxobs carries source reads, so only it has a stale context figure.
func checkMetric(t *testing.T, fixture string, got metricResult, want metricWant) {
	t.Helper()
	what := fixture + " metric " + got.ID
	switch {
	case got.ID == "stale-context" && fixture == "ctxobs":
		harness.Equal(t, what, []any{got.Status, got.Numerator, got.Denominator},
			[]any{"available", new(0), new(staleContextKnown)})
	case got.ID == "stale-context":
		harness.Equal(t, what, []any{got.Status, got.Numerator}, []any{"unavailable", (*int)(nil)})
	case want.Unavailable != "":
		harness.Equal(t, what+" status", got.Status, "unavailable")
		reason := harness.Deref(t, got.Reason, what+" reason")
		if !strings.Contains(reason, want.Unavailable) {
			t.Errorf("%s reason %q does not contain %q", what, reason, want.Unavailable)
		}
	default:
		harness.Equal(t, what, []*int{got.Numerator, got.Denominator}, []*int{want.Numerator, want.Denominator})
	}
}

// checkOmissionKind compares an omission kind of the summary with its reference.
func checkOmissionKind(t *testing.T, fixture string, got omissionKind, want omissionWant) {
	t.Helper()
	what := fixture + " omission " + got.Kind
	switch {
	case got.Kind == "stale_context" && fixture == "ctxobs":
		harness.Equal(t, what, []any{got.Status, got.Count}, []any{"available", new(0)})
	case got.Kind == "stale_context":
		harness.Equal(t, what, []any{got.Status, got.Count}, []any{"unavailable", (*int)(nil)})
	case want.Unavailable == "":
		harness.Equal(t, what, []any{got.Status, got.Count}, []any{"available", new(want.Count)})
	default:
		harness.Equal(t, what, []any{got.Status, got.Count}, []any{"unavailable", (*int)(nil)})
		reason := harness.Deref(t, got.Reason, what+" reason")
		if !strings.Contains(reason, want.Unavailable) {
			t.Errorf("%s reason %q does not contain %q", what, reason, want.Unavailable)
		}
	}
}

// withoutStaleContext is the omission counts per conversation without the stale_context kind, and without the
// conversations left with no kind.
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

// omissionsByConversation counts the omissions of an environment (base is /api/v1/environments/<id>) per conversation
// key and kind, from the omissions list of the read API (first 100 conversations).
func (u *upgrade) omissionsByConversation(t *testing.T, base string) map[string]map[string]int {
	t.Helper()
	keyOf := map[string]string{}
	for _, c := range listAll[conversationBody](t, u, base+"/conversations?"+harness.Window+"&limit=100") {
		keyOf[c.Ref] = c.Key
	}
	perConversation := map[string]map[string]int{}
	for _, o := range listAll[omissionItem](t, u, base+"/omissions?"+harness.Window+"&limit=100") {
		key, known := keyOf[harness.Deref(t, o.ConversationRef, "omission conversation")]
		if !known {
			t.Fatalf("omission of the conversation %q, which the list of conversations lacks", *o.ConversationRef)
		}
		if perConversation[key] == nil {
			perConversation[key] = map[string]int{}
		}
		perConversation[key][o.Kind]++
	}
	return perConversation
}
