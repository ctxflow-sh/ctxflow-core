//go:build integration

package ingest

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const dupSpan = "eeeeeeeeeeeeee01"

// dupRequest is the span dupSpan with the name and the content, of an end user.
func dupRequest(name, input string) map[string]any {
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{
		ingSpan(dupSpan, name, str("ctxflow.end_user.id", "user-9"), str("input.value", input)),
	}})
}

// dupText is a stored text of the duplicate span test.
type dupText struct {
	Seq   int    `db:"seq"`
	Value string `db:"value"`
}

// endUserFirst is the first_seq of the end_user_trace rows of an environment.
func endUserFirst(t *testing.T, tenant harness.Tenant) []int {
	t.Helper()
	return harness.Rows[int](t, `select first_seq::int from end_user_trace where environment_id = $1`, tenant.EnvironmentID)
}

func (f *ingestSuite) duplicateSpan(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "dup")
	beforeB := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, dupRequest("first", "one")), harness.WireJSON)
	afterFirst := harness.Events(t, tenant)
	requireKinds(t, afterFirst, "resource", "scope", "span")

	// identical resend
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, dupRequest("first", "one")), harness.WireJSON)
	afterSecond := harness.Events(t, tenant)
	requireKinds(t, afterSecond, "resource", "scope", "span", "span")
	harness.AssertChain(t, afterSecond, tenant)
	harness.Equal(t, "the first rows", afterSecond[:3], afterFirst)
	harness.Equal(t, "content_hash of the copy", afterSecond[3].ContentHash, afterSecond[2].ContentHash)
	harness.Equal(t, "seq of the copy", afterSecond[3].Seq, 4)
	harness.Equal(t, "span seqs", harness.Rows[int](t, `select seq::int from span where environment_id = $1 order by seq`, tenant.EnvironmentID), []int{3, 4})
	harness.Equal(t, "span_text", harness.Rows[dupText](t,
		`select seq::int as seq, value from span_text where environment_id = $1 order by seq`, tenant.EnvironmentID),
		[]dupText{{3, "one"}, {4, "one"}})
	harness.Equal(t, "spans counted", harness.UsageSpans(t, tenant), 2)
	harness.Equal(t, "end_user_trace", endUserFirst(t, tenant), []int{3})

	// changed content under the same ids: the read shows the newest copy
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, dupRequest("renamed", "two")), harness.WireJSON)
	rows := harness.Events(t, tenant)
	if len(rows) != 5 {
		t.Fatalf("%d ledger rows, want 5", len(rows))
	}
	harness.AssertChain(t, rows, tenant)
	if rows[4].ContentHash == rows[2].ContentHash {
		t.Error("the changed copy has the content_hash of the first one")
	}
	f.assertNewestCopy(t, cookie, tenant)
	harness.Equal(t, "spans counted", harness.UsageSpans(t, tenant), 3)
	harness.Equal(t, "end_user_trace", endUserFirst(t, tenant), []int{3})
	harness.Equal(t, "chain verify", f.verify(t, cookie, tenant), map[string]any{"ok": true, "checked": float64(5)})
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, beforeB)
}

// assertNewestCopy checks that the span list and the trace show one span, the renamed one.
func (f *ingestSuite) assertNewestCopy(t *testing.T, cookie string, tenant harness.Tenant) {
	t.Helper()
	spans := f.spans(t, cookie, tenant)
	harness.Equal(t, "spans listed", len(spans), 1)
	span := harness.First(t, spans, "listed span")
	harness.Equal(t, "span", []string{span.SpanID, span.Name}, []string{dupSpan, "renamed"})
	trace := f.trace(t, cookie, tenant, ingTrace)
	harness.Equal(t, "trace spanCount", trace.Summary.SpanCount, 1)
	names := make([]string, len(trace.Spans))
	for i, s := range trace.Spans {
		names[i] = s.Name
	}
	harness.Equal(t, "trace spans", names, []string{"renamed"})
}
