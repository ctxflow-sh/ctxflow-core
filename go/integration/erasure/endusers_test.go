//go:build integration

// Package erasure tests the end-user erasure and the keys that name an end user on a span.
package erasure

import (
	"net/http"
	"regexp"
	"slices"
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

type erasureCounts struct{ Traces, Conversations int }

type searchBody struct{ Rows []erasureCounts }

type pageOf[T any] struct{ Items []T }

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
	return harness.Get(t, k.s, k.cookie, "/api/v1/environments/"+k.tenant.EnvironmentID+path)
}

// actionUsers is the end users of the tools page.
func (k *sdkKeys) actionUsers(t *testing.T) []string {
	t.Helper()
	var refs []string
	for _, item := range harness.OK[pageOf[struct{ UserRef string }]](t, k.get(t, "/actions/users?"+harness.Window+"&limit=100")).Items {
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
		found := harness.OK[searchBody](t, k.post(t, "search", id))
		harness.Equal(t, "rows of "+id, found.Rows, []erasureCounts{{Traces: 1, Conversations: 1}})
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
	for _, i := range harness.OK[pageOf[struct{ TraceID string }]](t, k.get(t, "/traces?limit=100")).Items {
		traces = append(traces, i.TraceID)
	}
	harness.Equal(t, "traces", traces, []string{harness.TraceOf(other.turn)})
	var principals []*string
	for _, i := range harness.OK[pageOf[struct{ PrincipalRef *string }]](t, k.get(t, "/conversations?"+harness.Window+"&limit=100")).Items {
		principals = append(principals, i.PrincipalRef)
	}
	harness.Equal(t, "conversations", principals, []*string{harness.Ptr(other.id)})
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

// TestEndUserKeysSQL checks that the SQL function that decides whether a trace names a user reads the same keys as the core.
func TestEndUserKeysSQL(t *testing.T) {
	t.Run("lists in ctxflow_trace_names_user the same end-user keys the core reads", func(t *testing.T) {
		def := harness.One[string](t, `select pg_get_functiondef('public.ctxflow_trace_names_user(text,text,text,text,text)'::regprocedure)`)
		array := regexp.MustCompile(`ARRAY\[([^\]]*)\]`).FindStringSubmatch(def)
		if array == nil {
			t.Fatalf("no ARRAY in the function: %s", def)
		}
		var sqlKeys []string
		for _, m := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(array[1], -1) {
			sqlKeys = append(sqlKeys, m[1])
		}
		slices.Sort(sqlKeys)
		want := slices.Sorted(slices.Values(harness.EndUserKeys))
		harness.Equal(t, "keys", sqlKeys, want)
	})
}
