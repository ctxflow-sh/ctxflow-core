//go:build integration

package erasure

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// sharedSuite is a server and the instant the spans of the shared-trace cases are dated from.
type sharedSuite struct {
	s   *harness.Server
	now string
}

// sharedSpan is a span of a trace of the shared-trace cases: from and to are ms from now.
type sharedSpan struct {
	n, parent, from, to int
	attrs               []harness.KeyValue
}

// The users of the shared-trace cases.
const (
	frank = "u-frank"
	gina  = "u-gina"
	solo  = "u-solo"
)

// bare is the attributes of an agent span that names no user.
var bare = []harness.KeyValue{harness.Attribute("openinference.span.kind", "AGENT")}

// agent is the attributes of an agent turn of a user in a conversation.
func agent(user, conv string) []harness.KeyValue {
	return append(slices.Clone(bare), harness.Attribute("user.id", user), harness.Attribute("session.id", conv))
}

// trace is one request with every span of the trace `id` under one service; a root is named as a request, a child child.
func (f *sharedSuite) trace(id string, spans ...sharedSpan) map[string]any {
	otlp := make([]harness.OTLPSpan, len(spans))
	for i, s := range spans {
		o := harness.WireSpanOptions{
			TraceID: strings.Repeat(id, 32)[:32], SpanID: harness.SpanOf(s.n), Name: "POST /batch/answer", Kind: 1,
			Start: harness.Nano(f.now, s.from), End: harness.Nano(f.now, s.to), Status: map[string]any{"code": 1}, Attributes: s.attrs,
		}
		if s.parent != 0 {
			o.ParentSpanID, o.Name = harness.SpanOf(s.parent), "child"
		}
		otlp[i] = harness.WireSpan(o)
	}
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "batch-api")}, Scope: map[string]any{"name": "it.shared"}, Spans: otlp,
	})
}

// search looks a user up as the owner and returns the lookup.
func (f *sharedSuite) search(t *testing.T, tenant harness.Tenant, cred harness.Credential, user string) erasureSearch {
	t.Helper()
	return harness.OKExact[erasureSearch](t, harness.API(t, f.s, cred, "POST", endUsersPath(tenant.ProjectID)+"/search", map[string]any{"userId": user}))
}

// ingest posts the traces to the key of the environment.
func (f *sharedSuite) ingest(t *testing.T, secret string, bodies ...map[string]any) {
	t.Helper()
	for _, body := range bodies {
		harness.IngestOK(t, f.s, secret, body)
	}
}

// userTurns lists "user/turns" of the other users of a lookup, in the order the lookup gives them.
func userTurns(shared erasureShared) []string {
	return harness.Pluck(shared.Users, func(u sharedUser) string { return u.UserRef + "/" + strconv.Itoa(u.Turns) })
}

// TestEndUserSharedTraces checks the lookup of an end user on traces shared by several users.
func TestEndUserSharedTraces(t *testing.T) {
	f := &sharedSuite{s: harness.StartServer(t), now: time.Now().UTC().Format(time.RFC3339)}
	t.Run("counts only the user's own turn and lists the other user", f.ownTurn)
	t.Run("marks only on downstream spans: the turns resolve to no user, they are not 'other users'", f.downstream)
	t.Run("lists another user's span outside any turn", f.outsideTurn)
	t.Run("lists other users of a trace with no turns", f.noTurns)
	t.Run("reports each environment of a user", f.eachEnvironment)
}

func (f *sharedSuite) ownTurn(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "shared")
	cred := harness.Credential{Cookie: cookie}
	f.ingest(t, tenant.Secret,
		f.trace("5a",
			sharedSpan{n: 1, from: -5000, to: -4000, attrs: noAttributes},
			sharedSpan{n: 2, parent: 1, from: -5000, to: -4800, attrs: agent(frank, "conv-frank")},
			sharedSpan{n: 3, parent: 2, from: -4950, to: -4850, attrs: noAttributes},
			sharedSpan{n: 4, parent: 1, from: -4500, to: -4300, attrs: agent(gina, "conv-gina")},
			sharedSpan{n: 5, parent: 4, from: -4450, to: -4350, attrs: noAttributes}),
		f.trace("6b",
			sharedSpan{n: 1, from: -3000, to: -2800, attrs: agent(solo, "conv-solo")},
			sharedSpan{n: 2, parent: 1, from: -2950, to: -2850, attrs: noAttributes}))
	got := f.search(t, tenant, cred, frank)
	harness.Equal(t, "rows", got.Rows, []erasureRow{{Environment: "prod", Traces: 1, Spans: 2, Conversations: 1, Turns: 1}})
	harness.Equal(t, "shared", got.Shared, erasureShared{
		Users: []sharedUser{{Environment: "prod", UserRef: gina, Turns: 1, Conversations: []string{"conv-gina"}}},
	})
	other := f.search(t, tenant, cred, gina)
	row := harness.First(t, other.Rows, "rows of gina")
	harness.Equal(t, "spans and turns of gina", [2]int{row.Spans, row.Turns}, [2]int{2, 1})
	harness.Equal(t, "users sharing with gina", harness.Pluck(other.Shared.Users, func(u sharedUser) string { return u.UserRef }), []string{frank})
	alone := f.search(t, tenant, cred, solo)
	row = harness.First(t, alone.Rows, "rows of solo")
	harness.Equal(t, "traces, spans and turns of solo", [3]int{row.Traces, row.Spans, row.Turns}, [3]int{1, 2, 1})
	harness.Equal(t, "shared", alone.Shared, erasureShared{Users: []sharedUser{}})
}

func (f *sharedSuite) downstream(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "downstream")
	cred := harness.Credential{Cookie: cookie}
	f.ingest(t, tenant.Secret, f.trace("7c",
		sharedSpan{n: 1, from: -5000, to: -4000, attrs: noAttributes},
		sharedSpan{n: 2, parent: 1, from: -5000, to: -4800, attrs: bare},
		sharedSpan{n: 3, parent: 2, from: -4950, to: -4850, attrs: []harness.KeyValue{harness.Attribute("user.id", frank)}},
		sharedSpan{n: 4, parent: 1, from: -4500, to: -4300, attrs: bare},
		sharedSpan{n: 5, parent: 4, from: -4450, to: -4350, attrs: []harness.KeyValue{harness.Attribute("user.id", gina)}}))
	got := f.search(t, tenant, cred, frank)
	row := harness.First(t, got.Rows, "rows of frank")
	harness.Equal(t, "traces and turns", [2]int{row.Traces, row.Turns}, [2]int{1, 0})
	harness.Equal(t, "unresolved turns", got.Shared.UnresolvedTurns, 2)
	harness.Equal(t, "users", got.Shared.Users, []sharedUser{{Environment: "prod", UserRef: gina, Conversations: []string{}}})
}

func (f *sharedSuite) outsideTurn(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "outside")
	cred := harness.Credential{Cookie: cookie}
	f.ingest(t, tenant.Secret, f.trace("8d",
		sharedSpan{n: 1, from: -5000, to: -4000, attrs: noAttributes},
		sharedSpan{n: 2, parent: 1, from: -5000, to: -4800, attrs: agent(frank, "conv-frank")},
		sharedSpan{n: 3, parent: 1, from: -4500, to: -4300, attrs: agent(solo, "conv-solo")},
		sharedSpan{n: 4, parent: 1, from: -4200, to: -4100, attrs: []harness.KeyValue{harness.Attribute("user.id", gina)}}))
	got := f.search(t, tenant, cred, frank)
	row := harness.First(t, got.Rows, "rows of frank")
	harness.Equal(t, "turns and spans", [2]int{row.Turns, row.Spans}, [2]int{1, 1})
	harness.Equal(t, "other users", userTurns(got.Shared), []string{solo + "/1", gina + "/0"})
}

func (f *sharedSuite) noTurns(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "noturns")
	cred := harness.Credential{Cookie: cookie}
	f.ingest(t, tenant.Secret, f.trace("9e",
		sharedSpan{n: 1, from: -5000, to: -4000, attrs: []harness.KeyValue{harness.Attribute("user.id", frank)}},
		sharedSpan{n: 2, parent: 1, from: -4900, to: -4800, attrs: []harness.KeyValue{harness.Attribute("user.id", gina)}}))
	got := f.search(t, tenant, cred, frank)
	row := harness.First(t, got.Rows, "rows of frank")
	harness.Equal(t, "traces, turns and spans", [3]int{row.Traces, row.Turns, row.Spans}, [3]int{1, 0, 0})
	harness.Equal(t, "other users", harness.Pluck(got.Shared.Users, func(u sharedUser) string { return u.UserRef }), []string{gina})
}

func (f *sharedSuite) eachEnvironment(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "multienv")
	stage := harness.SeedEnvironment(t, tenant, "stage")
	cred := harness.Credential{Cookie: cookie}
	two := func(id, other string) map[string]any {
		return f.trace(id,
			sharedSpan{n: 1, from: -5000, to: -4000, attrs: noAttributes},
			sharedSpan{n: 2, parent: 1, from: -5000, to: -4800, attrs: agent(frank, "conv-f")},
			sharedSpan{n: 3, parent: 1, from: -4500, to: -4300, attrs: agent(other, "conv-o")})
	}
	f.ingest(t, tenant.Secret, two("a1", gina))
	f.ingest(t, stage.Secret, two("a2", solo))
	got := f.search(t, tenant, cred, frank)
	harness.Equal(t, "turns per environment", harness.Pluck(got.Rows, func(r erasureRow) string { return r.Environment + "/" + strconv.Itoa(r.Turns) }),
		[]string{"prod/1", "stage/1"})
	others := harness.Pluck(got.Shared.Users, func(u sharedUser) string { return u.Environment + "/" + u.UserRef })
	slices.Sort(others)
	harness.Equal(t, "other users per environment", others, []string{"prod/" + gina, "stage/" + solo})
}
