//go:build integration

package erasure

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// hiddenTrace is the number of the trace of the case that hides the detail reads.
const hiddenTrace = 10

func (f *eraseSuite) hiddenDetails(t *testing.T) {
	a := f.w.A
	owner := a.As(harness.RoleOwner)
	user := f.user("r1-user")
	private := "private text of " + user
	body := func(specs ...traceSpan) map[string]any {
		return f.traceBody("erase-lifecycle", "it.erasure.lifecycle", hiddenTrace, specs...)
	}
	harness.IngestAll(t, f.s, a.IngestKey,
		// The spans without user arrive first, in two requests; the naming span comes last.
		body(traceSpan{n: 3, parent: 2, attrs: []harness.KeyValue{harness.Attribute("peer.service", "db")}}),
		body(traceSpan{n: 2, parent: 1, attrs: []harness.KeyValue{harness.Attribute("peer.service", "vendor")}}),
		body(traceSpan{n: 1, attrs: agentAttributes(user, "r1-conv")}))
	trace := harness.TraceOf(hiddenTrace)
	harness.Equal(t, "span rows", traceRows(t, "span", a.Tenant.EnvironmentID, trace), 3)
	harness.AssertHas(t, "span traces", f.spanTraces(t, owner, a.Tenant), trace)
	found := harness.OK[erasureSearch](t, f.act(t, owner, a.Tenant.ProjectID, "search", user))
	row := harness.Only(t, found.Rows, "rows")
	harness.Equal(t, "traces and spans", [2]int{row.Traces, row.Spans}, [2]int{1, 3})

	// The detail reads of the contract (traces/{traceRef}, turns/{turnRef} and its neighbours and text).
	page := harness.OK[tracePage](t, harness.Get(t, f.s, owner, envPath(a.Tenant)+"/traces?limit=100"))
	item := harness.Find(t, page.Items, "the trace in the traces read", func(i traceItem) bool { return i.TraceID == trace })
	turn := envPath(a.Tenant) + "/turns/" + trace + "-" + harness.SpanOf(hiddenTrace*100+1)
	details := []string{envPath(a.Tenant) + "/traces/" + item.TraceRef, turn, turn + "/neighbours", turn + "/text"}
	read := func(want int) {
		t.Helper()
		for _, path := range details {
			res := harness.Get(t, f.s, owner, path)
			if want == http.StatusOK {
				harness.Equal(t, path, res.Status, want)
				continue
			}
			harness.AssertDefined(t, res, want, "NOT_FOUND")
			// The text of the user does not leak while the erasure is pending.
			if strings.Contains(string(res.Body), private) {
				t.Errorf("%s leaks the text of the user: %s", path, res.Body)
			}
		}
	}
	// Positive control: the reads answer 200 before the erasure, and the text read shows the text.
	read(http.StatusOK)
	if text := harness.Get(t, f.s, owner, details[3]); !strings.Contains(string(text.Body), private) {
		t.Errorf("the text read does not show the text: %s", text.Body)
	}

	f.act(t, owner, a.Tenant.ProjectID, "erase", user).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "span rows", traceRows(t, "span", a.Tenant.EnvironmentID, trace), 0)
	harness.AssertLacks(t, "traces", f.traces(t, owner, a.Tenant), trace)
	harness.AssertLacks(t, "span traces", f.spanTraces(t, owner, a.Tenant), trace)
	harness.AssertLacks(t, "conversations", f.principals(t, owner, a.Tenant), user)
	harness.Equal(t, "ledger rows", traceRows(t, "evidence_event", a.Tenant.EnvironmentID, trace), 3)
	read(http.StatusNotFound)

	f.act(t, owner, a.Tenant.ProjectID, "erase/cancel", user).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "span rows", traceRows(t, "span", a.Tenant.EnvironmentID, trace), 3)
	harness.AssertHas(t, "traces", f.traces(t, owner, a.Tenant), trace)
	harness.AssertHas(t, "span traces", f.spanTraces(t, owner, a.Tenant), trace)
	read(http.StatusOK)
}
