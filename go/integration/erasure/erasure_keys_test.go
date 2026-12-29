//go:build integration

package erasure

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// agentRoot is the attributes of a bare agent root span.
var agentRoot = harness.Attribute("openinference.span.kind", "AGENT")

// searchRow looks a user up and returns the one row of the lookup (the one environment the test has).
func (f *eraseSuite) searchRow(t *testing.T, cred harness.Credential, projectID, user string) erasureRow {
	t.Helper()
	found := harness.OK[erasureSearch](t, f.act(t, cred, projectID, "search", user))
	return harness.Only(t, found.Rows, "rows of "+user)
}

func (f *eraseSuite) wherever(t *testing.T) {
	userE, userN, userB := f.user("user-e"), f.user("user-n"), f.user("user-b")
	tenant, cookie := harness.SeedOwnedTenant(t, "erase-keys")
	cred := harness.Credential{Cookie: cookie}
	// scope and service of the generic spans of these cases
	generic := func(trace int, specs ...traceSpan) map[string]any {
		return f.traceBody("generic-service", "it.erasure", trace, specs...)
	}
	harness.IngestAll(t, f.s, tenant.Secret,
		// E: enduser.id only (no OpenInference user.id).
		generic(11, traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot}},
			traceSpan{n: 2, parent: 1, attrs: []harness.KeyValue{harness.Attribute("enduser.id", userE), harness.Attribute("input.value", "text "+userE)}}),
		// N: user.id only on a child span, not on the root.
		generic(12, traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot}},
			traceSpan{n: 2, parent: 1, attrs: []harness.KeyValue{harness.Attribute("user.id", userN)}}),
		// Other: stays.
		generic(13, traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot, harness.Attribute("user.id", userB)}}))
	for _, u := range []struct {
		user  string
		trace int
	}{{userE, 11}, {userN, 12}} {
		row := f.searchRow(t, cred, tenant.ProjectID, u.user)
		harness.Equal(t, "environment, traces and spans of "+u.user, [3]any{row.Environment, row.Traces, row.Spans}, [3]any{"prod", 1, 2})
		harness.OK[erasureResult](t, f.act(t, cred, tenant.ProjectID, "erase", u.user))
		harness.AssertLacks(t, "traces", f.traces(t, cred, tenant), harness.TraceOf(u.trace))
		harness.Equal(t, "span rows of "+u.user, spanTraceCount(t, tenant.EnvironmentID, harness.TraceOf(u.trace)), 0)
	}
	// B's trace is untouched.
	harness.AssertHas(t, "traces", f.traces(t, cred, tenant), harness.TraceOf(13))
	harness.Equal(t, "span rows of B", spanTraceCount(t, tenant.EnvironmentID, harness.TraceOf(13)), 1)

	ageErasures(t, tenant.TenantID, "")
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == 2 }, 0)
	harness.Equal(t, "tables that mention E", harness.TablesMentioning(t, userE), []string(nil))
	harness.Equal(t, "tables that mention N", harness.TablesMentioning(t, userN), []string(nil))
	harness.Equal(t, "tombstones", harness.One[int](t,
		`select count(*)::int from evidence_event where environment_id = $1 and redacted_at is not null`, tenant.EnvironmentID), 4)
	harness.Equal(t, "lookup rows", harness.One[int](t, `select count(*)::int from end_user_trace where tenant_id = $1`, tenant.TenantID), 1)
	harness.Equal(t, "traces", f.traces(t, cred, tenant), []string{harness.TraceOf(13)})
}

func (f *eraseSuite) nestedTurns(t *testing.T) {
	user := f.user("user-nest")
	tenant, cookie := harness.SeedOwnedTenant(t, "erase-nested")
	cred := harness.Credential{Cookie: cookie}
	generic := func(trace int, specs ...traceSpan) map[string]any {
		return f.traceBody("generic-service", "it.erasure", trace, specs...)
	}
	conversation := harness.Attribute("session.id", "conv-nest")
	// agent -> tool -> sub-agent in one trace, and a plain agent in a second trace.
	harness.IngestAll(t, f.s, tenant.Secret,
		generic(31,
			traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot, harness.Attribute("user.id", user), conversation}},
			traceSpan{n: 2, parent: 1, attrs: []harness.KeyValue{harness.Attribute("openinference.span.kind", "TOOL"), harness.Attribute("tool.name", "delegate")}},
			traceSpan{n: 3, parent: 2, attrs: []harness.KeyValue{agentRoot, conversation}}),
		generic(32, traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot, harness.Attribute("user.id", user), conversation}}))
	row := f.searchRow(t, cred, tenant.ProjectID, user)
	// What the conversation API shows for the conversation of the user.
	list := harness.OK[harness.Page[struct{ Ref string }]](t, harness.Get(t, f.s, cred, tenant.API()+"/conversations?"+harness.Window+"&limit=100"))
	conversationRef := harness.Only(t, list.Items, "conversations").Ref
	turns := harness.OK[harness.Page[struct{}]](t, harness.Get(t, f.s, cred, tenant.API()+"/conversations/"+conversationRef+"/turns"))
	harness.Equal(t, "traces, conversations and turns of the lookup", [3]int{row.Traces, row.Conversations, row.Turns},
		[3]int{2, len(list.Items), len(turns.Items)})
	// The sub-agent under the tool is no turn: one turn per trace.
	harness.Equal(t, "turns", len(turns.Items), 2)
}

func (f *eraseSuite) sharedLabel(t *testing.T) {
	alice, carol := f.user("alice"), f.user("carol")
	tenant, cookie := harness.SeedOwnedTenant(t, "erase-shared")
	cred := harness.Credential{Cookie: cookie}
	// Same session, two users; alice is ingested last, so her principal is the label.
	harness.IngestAll(t, f.s, tenant.Secret, f.turnBody(31, carol, "sess-shared", false), f.turnBody(32, alice, "sess-shared", false))
	harness.Equal(t, "label", f.principals(t, cred, tenant), []string{alice})

	f.act(t, cred, tenant.ProjectID, "erase", alice).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "label after the erase", f.principals(t, cred, tenant), []string{carol})
	harness.Equal(t, "span rows of alice", harness.One[int](t,
		`select count(*)::int from span where environment_id = $1 and end_user_ref = $2`, tenant.EnvironmentID, alice), 0)
	// The user filter does not list the erased id either.
	filtered := harness.Get(t, f.s, cred, tenant.API()+"/conversations?"+harness.Window+"&user="+alice)
	harness.Equal(t, "conversations of the erased user", len(harness.OK[harness.Page[struct{}]](t, filtered).Items), 0)

	f.act(t, cred, tenant.ProjectID, "erase/cancel", alice).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "label after the cancel", f.principals(t, cred, tenant), []string{alice})
}

// appDenied is a statement the app role must not run, its arguments out of the tenant, and the error it gets.
type appDenied struct {
	name, sql, says string
	args            func(harness.Tenant) []any
}

// tenantAndProject is the tenant and the project, the arguments of a statement the app role must not run.
func tenantAndProject(tn harness.Tenant) []any { return []any{tn.TenantID, tn.ProjectID} }

// projectOnly is the project, the argument of a statement the app role must not run.
func projectOnly(tn harness.Tenant) []any { return []any{tn.ProjectID} }

// tenantProjectEnvironment is the tenant, the project and the environment, the arguments of a statement the app role must
// not run.
func tenantProjectEnvironment(tn harness.Tenant) []any {
	return []any{tn.TenantID, tn.ProjectID, tn.EnvironmentID}
}

func (f *eraseSuite) appPrivileges(t *testing.T) {
	tenant := harness.SeedTenant(t, "erase-priv")
	for _, c := range []appDenied{
		{"insert into the erasure table", `insert into end_user_erasure (id, tenant_id, project_id, user_ref, requested_at)
			values (gen_random_uuid()::text, $1, $2, 'x', now() - interval '30 days')`, "permission denied", tenantAndProject},
		{"update the erasure table", `update end_user_erasure set requested_at = now() - interval '30 days'`, "permission denied", nil},
		{"insert into the erasure trace table", `insert into end_user_erasure_trace (erasure_id, tenant_id, project_id, environment_id, trace_id)
			values ('x', $1, $2, $3, 'y')`, "permission denied", tenantProjectEnvironment},
		{"update the ledger", `update evidence_event set payload = '{"redacted": true}'::jsonb`, "permission denied", nil},
		// The lookup is insert and read only for the app role.
		{"update the lookup", `update end_user_trace set first_seq = 0`, "permission denied", nil},
		{"delete from the lookup", `delete from end_user_trace`, "permission denied", nil},
		// The definer functions refuse a tenant other than the transaction's.
		{"request for another tenant", `select * from ctxflow_erasure_request('other-tenant', $1, 'x', 'x', array['ctxflow.end_user.id'])`, "not the tenant or project", projectOnly},
		// The audit names who asks: a user that is not a member of the organization is refused.
		{"request by a user who is not a member", `select * from ctxflow_erasure_request($1, $2, 'x', 'not-a-member', array['ctxflow.end_user.id'])`, "not a member", tenantAndProject},
	} {
		var args []any
		if c.args != nil {
			args = c.args(tenant)
		}
		harness.AssertErrorHas(t, c.name, harness.AppExec(t, tenant.TenantID, tenant.ProjectID, c.sql, args...), c.says)
	}
}
