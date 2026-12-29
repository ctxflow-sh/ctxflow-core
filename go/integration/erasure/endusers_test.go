//go:build integration

// Package erasure tests the end-user erasure and the keys that name an end user on a span.
package erasure

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// endUserKey is the SDK key of the end user (the ctxflow namespace).
const endUserKey = "ctxflow.end_user.id"

// sdkUser is an end user sent as ctxflow.end_user.id, and which span of their turn carries the mark.
type sdkUser struct {
	id            string
	turn          int
	root, onChild bool
}

// turnBody is one turn: an agent root and a tool call; each carries the end-user mark only when asked.
func turnBody(u sdkUser) map[string]any {
	at := time.Now().Add(-time.Duration(u.turn) * time.Second).UTC().Format(time.RFC3339)
	root := []harness.KeyValue{
		harness.Attribute("ctxflow.agent.operation", "invoke"),
		harness.Attribute("ctxflow.conversation.id", "conv-"+u.id),
	}
	tool := []harness.KeyValue{
		harness.Attribute("ctxflow.tool.name", "lookup"),
		harness.Attribute("ctxflow.tool.kind", "tool"),
		harness.Attribute("ctxflow.tool.status", "OK"),
	}
	if u.root {
		root = append(root, harness.Attribute(endUserKey, u.id))
	}
	if u.onChild {
		tool = append(tool, harness.Attribute(endUserKey, u.id))
	}
	return harness.RequestBody("sdk-keys-agent",
		harness.NewSpan(harness.SpanOptions{Name: "agent.turn", Trace: u.turn, Span: u.turn*10 + 1, At: at, To: 500, Attributes: root}),
		harness.NewSpan(harness.SpanOptions{Name: "agent.tool_call", Trace: u.turn, Span: u.turn*10 + 2, Parent: u.turn*10 + 1, At: at, To: 500, Attributes: tool}))
}

// sdkKeys is the tenant and the session the end-user checks read as, on one server.
type sdkKeys struct {
	s      *harness.Server
	cookie harness.Credential
	tenant harness.Tenant
}

func (k *sdkKeys) post(t *testing.T, action, userID string) harness.Resp {
	t.Helper()
	return harness.API(t, k.s, k.cookie, http.MethodPost, "/api/v1/projects/"+k.tenant.ProjectID+"/end-users/"+action, map[string]any{"userId": userID})
}

func (k *sdkKeys) get(t *testing.T, path string) harness.Resp {
	t.Helper()
	return harness.Get(t, k.s, k.cookie, k.tenant.API()+path)
}

// actionUsers is the end users of the tools page.
func (k *sdkKeys) actionUsers(t *testing.T) []string {
	t.Helper()
	var refs []string
	for _, item := range harness.OK[harness.Page[struct{ UserRef string }]](t, k.get(t, "/actions/users?"+harness.Window+"&limit=100")).Items {
		refs = append(refs, item.UserRef)
	}
	return refs
}

func (k *sdkKeys) waitActionUsers(t *testing.T, want ...string) {
	t.Helper()
	harness.Eventually(t, 60*time.Second, func() (struct{}, bool) {
		got := k.actionUsers(t)
		return struct{}{}, !slices.ContainsFunc(want, func(id string) bool { return !slices.Contains(got, id) })
	})
}

// TestEndUserSDKKeys checks the erasure of users sent as ctxflow.end_user.id.
func TestEndUserSDKKeys(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("finds, erases and cancels them whichever span holds the mark, and every view follows", func(t *testing.T) {
		suffix := uuid.NewString()[:8]
		users := []sdkUser{
			{id: "sdk-both-" + suffix, turn: 31, root: true, onChild: true},
			{id: "sdk-parent-" + suffix, turn: 32, root: true},
			{id: "sdk-child-" + suffix, turn: 33, onChild: true},
		}
		other := sdkUser{id: "sdk-other-" + suffix, turn: 34, root: true, onChild: true}
		tenant := harness.SeedTenant(t, "sdk-keys")
		k := &sdkKeys{s: s, tenant: tenant, cookie: harness.Credential{Cookie: harness.SeedSession(t, tenant)}}
		var ids []string
		for _, u := range append(slices.Clone(users), other) {
			harness.IngestOK(t, s, tenant.Secret, turnBody(u))
			if u != other {
				ids = append(ids, u.id)
			}
		}
		k.searchEach(t, ids)
		// Tools per user agrees with the erasure lookup.
		k.waitActionUsers(t, ids...)
		k.cancelBringsBack(t, ids[0])
		k.eraseAll(t, ids, other)
	})
}

// searchEach checks that the erasure lookup finds each user, as one trace and one conversation.
func (k *sdkKeys) searchEach(t *testing.T, ids []string) {
	for _, id := range ids {
		found := harness.OK[erasureSearch](t, k.post(t, "search", id))
		harness.Equal(t, "traces and conversations of "+id, harness.Pluck(found.Rows, func(r erasureRow) [2]int { return [2]int{r.Traces, r.Conversations} }), [][2]int{{1, 1}})
	}
}

// cancelBringsBack checks that an erase hides a user from the tools page and that a cancel brings them back.
func (k *sdkKeys) cancelBringsBack(t *testing.T, id string) {
	harness.OK[struct{}](t, k.post(t, "erase", id))
	if slices.Contains(k.actionUsers(t), id) {
		t.Errorf("%s is still on the tools page after the erase", id)
	}
	harness.OK[struct{}](t, k.post(t, "erase/cancel", id))
	k.waitActionUsers(t, id)
}

// eraseAll erases every user and checks that every view hides them and keeps the other one.
func (k *sdkKeys) eraseAll(t *testing.T, ids []string, other sdkUser) {
	for _, id := range ids {
		harness.OK[struct{}](t, k.post(t, "erase", id))
	}
	var traces []string
	for _, i := range harness.OK[harness.Page[struct{ TraceID string }]](t, k.get(t, "/traces?limit=100")).Items {
		traces = append(traces, i.TraceID)
	}
	harness.Equal(t, "traces", traces, []string{harness.TraceOf(other.turn)})
	var principals []*string
	for _, i := range harness.OK[harness.Page[struct{ PrincipalRef *string }]](t, k.get(t, "/conversations?"+harness.Window+"&limit=100")).Items {
		principals = append(principals, i.PrincipalRef)
	}
	harness.Equal(t, "conversations", principals, []*string{new(other.id)})
	harness.Equal(t, "tools page", k.actionUsers(t), []string{other.id})
	exported := string(harness.Get(t, k.s, k.cookie, "/api/v1/projects/"+k.tenant.ProjectID+"/export").Body)
	for _, id := range ids {
		if strings.Contains(exported, id) {
			t.Errorf("the export still holds %s", id)
		}
	}
	if !strings.Contains(exported, other.id) {
		t.Errorf("the export lost %s", other.id)
	}
}

// compatEndUserKeys reads the keys that name an end user from the compatibility table: ctxflow.end_user.id and the source
// of every row that targets it and reads a span attribute (no "from", or "from" = span).
func compatEndUserKeys(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../internal/semconv/compat.json")
	if err != nil {
		t.Fatal(err)
	}
	var dialects []struct {
		Rows []struct{ Source, From, Target string }
	}
	if err := json.Unmarshal(raw, &dialects); err != nil {
		t.Fatal(err)
	}
	keys := []string{endUserKey}
	for _, d := range dialects {
		for _, r := range d.Rows {
			if r.Target == endUserKey && (r.From == "" || r.From == "span") {
				keys = append(keys, r.Source)
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// TestEndUserKeys checks that the end-user search and the erasure find and erase a trace whose ledger spans name the
// user under any key of the compatibility table (one source for the keys; no database function holds a key).
func TestEndUserKeys(t *testing.T) {
	f := startEraseSuite(t)
	keys := compatEndUserKeys(t)
	// Vercel AI SDK keys: userId (AC-3), our own documented key (AC-1) and the Langfuse convention (AC-2); the MLflow trace tag (AC-7).
	for _, want := range []string{
		"ai.telemetry.metadata.userId", "ai.telemetry.metadata.ctxflow_end_user_id", "ai.telemetry.metadata.langfuse_user_id", "mlflow.traceTag.ctxflow_end_user_id",
		"user.id", "enduser.id",
	} {
		if !slices.Contains(keys, want) {
			t.Fatalf("compat.json yields no end-user key %q: %v", want, keys)
		}
	}
	// AC-4: the context settings key is no end-user key any more.
	if slices.Contains(keys, "ai.settings.context.userId") {
		t.Fatalf("compat.json still yields the end-user key ai.settings.context.userId: %v", keys)
	}
	t.Run("finds and erases a trace that names the user under every key of the compatibility table", func(t *testing.T) {
		tenant, cookie := harness.SeedOwnedTenant(t, "erase-compat-keys")
		cred := harness.Credential{Cookie: cookie}
		type probe struct {
			key, user string
			trace     int
		}
		var probes []probe
		var bodies []map[string]any
		for i, key := range keys {
			p := probe{key: key, user: f.user("key" + strconv.Itoa(i)), trace: 50 + i}
			probes = append(probes, p)
			bodies = append(bodies, f.traceBody("generic-service", "it.erasure", p.trace,
				traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot, harness.Attribute(key, p.user)}}))
		}
		other := f.user("key-other")
		bodies = append(bodies, f.traceBody("generic-service", "it.erasure", 49,
			traceSpan{n: 1, attrs: []harness.KeyValue{agentRoot, harness.Attribute(endUserKey, other)}}))
		harness.IngestAll(t, f.s, tenant.Secret, bodies...)
		for _, p := range probes {
			row := f.searchRow(t, cred, tenant.ProjectID, p.user)
			harness.Equal(t, "traces and spans found under "+p.key, [2]int{row.Traces, row.Spans}, [2]int{1, 1})
		}
		for _, p := range probes {
			harness.OK[erasureResult](t, f.act(t, cred, tenant.ProjectID, "erase", p.user))
			harness.AssertLacks(t, "traces after the erase under "+p.key, f.traces(t, cred, tenant), harness.TraceOf(p.trace))
			harness.Equal(t, "span rows under "+p.key, spanTraceCount(t, tenant.EnvironmentID, harness.TraceOf(p.trace)), 0)
		}
		harness.Equal(t, "traces", f.traces(t, cred, tenant), []string{harness.TraceOf(49)})
		ageErasures(t, tenant.TenantID, "")
		harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == len(probes) }, 0)
		for _, p := range probes {
			harness.Equal(t, "tables that mention the user of "+p.key, harness.TablesMentioning(t, p.user), []string(nil))
		}
		harness.Equal(t, "tombstones", harness.One[int](t,
			`select count(*)::int from evidence_event where environment_id = $1 and redacted_at is not null`, tenant.EnvironmentID), len(probes))
		harness.Equal(t, "traces after the purge", f.traces(t, cred, tenant), []string{harness.TraceOf(49)})
	})
}
