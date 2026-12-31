//go:build integration

package trace

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestSpanRebuild(t *testing.T) {
	e := suite{s: harness.StartServer(t)}
	t.Run("isolates tenants, reads write no span rows, rejects invalid reads without waiting for a rebuild, and rebuilds the span rows in bounded batches", e.rebuildsInBatches)
	t.Run("drops the projection tag when an append finds another tag, so the rebuild projects the chain again", e.dropsProjectionTag)
	t.Run("rebuilds the chains of another projection tag at server start, without the command, and reports them to the instance admin", e.rebuildsAtStart)
}

// cursorOf is the where clause of the rebuild cursor row of the tenant, with the tenant, project and environment as $1, $2, $3.
const cursorOf = `tenant_id = $1 and project_id = $2 and environment_id = $3`

// spanCount counts the span rows of the tenant.
func spanCount(t *testing.T, tenant harness.Tenant) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from span where tenant_id = $1`, tenant.TenantID)
}

// lastSeq is the position of the rebuild cursor of the environment.
func lastSeq(t *testing.T, tenant harness.Tenant) int64 {
	t.Helper()
	return harness.One[int64](t, `select last_seq from span_rebuild_cursor where `+cursorOf, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
}

func (e suite) rebuildsInBatches(t *testing.T) {
	a, b := setup(t, "history-a"), setup(t, "history-b")
	many := make([]harness.OTLPSpan, 1001)
	for i := range many {
		many[i] = makeSpan(50, i+1)
	}
	e.upload(t, a.tenant, many...)
	e.upload(t, b.tenant, makeSpan(51, 1))
	bRef := harness.First(t, e.page(t, b.cred, base(b.tenant)+"/traces").Items, "traces of B").TraceRef
	args := []any{a.tenant.TenantID, a.tenant.ProjectID, a.tenant.EnvironmentID}
	harness.Exec(t, `delete from span where `+cursorOf, args...)
	harness.Exec(t, `delete from span_rebuild_cursor where `+cursorOf, args...)
	// Hold a real cursor row lock: invalid requests must be rejected without waiting for it.
	harness.Exec(t, `insert into span_rebuild_cursor (tenant_id, project_id, environment_id) values ($1, $2, $3)`, args...)
	release := harness.HoldLock(t, `select last_seq from span_rebuild_cursor where `+cursorOf+` for update`, args...)
	invalid := []string{
		base(a.tenant) + "/spans?traceId=invalid", base(a.tenant) + "/traces/not-a-ref", base(a.tenant) + "/spans?cursor=invalid",
		base(a.tenant) + "/traces?from=" + harness.Day(1) + "T00:00:00Z&to=" + harness.Day(0) + "T00:00:00Z",
	}
	var statuses []int
	for _, path := range invalid {
		statuses = append(statuses, harness.Get(t, e.s, a.cred, path).Status)
	}
	anonymous := harness.Raw(t, e.s, http.MethodGet, base(a.tenant)+"/spans?traceId=invalid", nil, nil).Status
	release()

	missingPath := base(a.tenant) + "/traces/" + strings.Repeat("a", 22)
	missingFirst := harness.Get(t, e.s, a.cred, missingPath)
	afterMissing, firstCursor := spanCount(t, a.tenant), lastSeq(t, a.tenant)
	missingAgain := harness.Get(t, e.s, a.cred, missingPath)
	harness.Equal(t, "statuses of the invalid reads", statuses, []int{400, 400, 400, 400})
	harness.Equal(t, "status of an anonymous read", anonymous, http.StatusUnauthorized)
	harness.Equal(t, "statuses of the missing trace", [2]int{missingFirst.Status, missingAgain.Status}, [2]int{404, 404})
	// Reads never project: nothing was written.
	harness.Equal(t, "span rows after a read of a missing trace", [2]int{afterMissing, spanCount(t, a.tenant)}, [2]int{0, 0})
	harness.Equal(t, "rebuild cursor after the second read", lastSeq(t, a.tenant), firstCursor)
	building := e.page(t, a.cred, base(a.tenant)+"/spans")
	harness.Equal(t, "indexing state before the rebuild", building.Indexing.State, "building")
	harness.Equal(t, "spans before the rebuild", building.Items, []item{})
	harness.Equal(t, "span rows after a read of the spans", spanCount(t, a.tenant), 0)

	// The rebuild is the command itself, as the app role (row-level security applies).
	e.s.SpanRebuild(t, a.tenant.EnvironmentID, "--batch-size", "400")
	harness.Equal(t, "indexing state after the rebuild", e.page(t, a.cred, base(a.tenant)+"/spans").Indexing.State, "ready")
	harness.Equal(t, "span rows after the rebuild", spanCount(t, a.tenant), 1001)
	harness.Get(t, e.s, a.cred, base(b.tenant)+"/traces").RequireStatus(t, http.StatusNotFound)
	harness.Get(t, e.s, a.cred, base(a.tenant)+"/traces/"+bRef).RequireStatus(t, http.StatusNotFound)
	harness.Raw(t, e.s, http.MethodGet, base(a.tenant)+"/spans", nil, nil).RequireStatus(t, http.StatusUnauthorized)
}

// projectionTag is the tag of the projection that the rebuild cursor of the environment carries (nil: none).
func projectionTag(t *testing.T, tenant harness.Tenant) *string {
	t.Helper()
	return harness.One[*string](t, `select projection_tag from span_rebuild_cursor where `+cursorOf, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
}

// setProjectionTag marks the chain of the environment as projected by another server.
func setProjectionTag(t *testing.T, tenant harness.Tenant, tag string) {
	t.Helper()
	harness.Exec(t, `update span_rebuild_cursor set projection_tag = $4 where `+cursorOf, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID, tag)
}

func (e suite) dropsProjectionTag(t *testing.T) {
	o := setup(t, "tag-guard")
	tenant := o.tenant
	listed := func(tag string) int {
		return len(harness.Rows[string](t, `select environment_id from ctxflow_span_rebuild_chains($1, false, $2, $3, 10)`,
			tag, tenant.ProjectID, tenant.EnvironmentID))
	}
	e.upload(t, tenant, makeSpan(60, 1))
	// A chain that starts here carries the tag of the running server.
	current := harness.Deref(t, projectionTag(t, tenant), "projection tag of a new chain")
	if !regexp.MustCompile(`^span-projection@`).MatchString(current) {
		t.Errorf("projection tag %q", current)
	}
	// Same tag: the append writes no tag and the chain stays unlisted.
	e.upload(t, tenant, makeSpan(60, 2))
	harness.Equal(t, "tag after an append with the same tag", projectionTag(t, tenant), &current)
	harness.Equal(t, "chains listed for the current tag", listed(current), 0)
	// Another tag (a server of another version marked the chain): the append drops it.
	setProjectionTag(t, tenant, "span-projection@other")
	e.upload(t, tenant, makeSpan(60, 3))
	harness.Equal(t, "tag after an append that finds another tag", projectionTag(t, tenant), (*string)(nil))
	harness.Equal(t, "chains listed for the current tag after the drop", listed(current), 1)
	e.s.SpanRebuild(t, tenant.EnvironmentID)
	harness.Equal(t, "tag after the rebuild", projectionTag(t, tenant), &current)
	harness.Equal(t, "chains listed after the rebuild", listed(current), 0)
}

// rebuildPending is the part of GET /api/v1/rebuild that the test reads: the chains that wait for a rebuild.
type rebuildPending struct {
	Pending int  `json:"pending"`
	Capped  bool `json:"capped"`
}

func (e suite) rebuildsAtStart(t *testing.T) {
	tenant := harness.SeedTenant(t, "auto-rebuild")
	email := "it-" + tenant.TenantID + "@example.test"
	cookie := harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: email}).Cookie}
	e.upload(t, tenant, makeSpan(70, 1))
	current := harness.Deref(t, projectionTag(t, tenant), "projection tag of a new chain")
	setProjectionTag(t, tenant, "span-projection@other")
	pending := func(s *harness.Server) rebuildPending {
		return harness.OKExact[rebuildPending](t, harness.Get(t, s, cookie, "/api/v1/rebuild"))
	}
	// `manual` mode (the default): nothing runs, and the field counts the chain.
	manual := harness.StartServer(t, harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", email))
	if got := pending(manual); got.Pending <= 0 {
		t.Errorf("pending chains in manual mode: %+v", got)
	}
	harness.Equal(t, "tag in manual mode", projectionTag(t, tenant), new("span-projection@other"))
	// `schema-manual`: the server brings the chain to the current tag by itself.
	harness.StartServer(t, harness.WithEnvMap(map[string]string{"CTXFLOW_INSTANCE_ADMINS": email, "CTXFLOW_UPGRADE_MODE": "schema-manual"}))
	last := harness.Eventually(t, time.Minute, func() (rebuildPending, bool) {
		got := pending(manual)
		return got, got.Pending == 0
	})
	harness.Equal(t, "pending chains", last, rebuildPending{Pending: 0, Capped: false})
	harness.Equal(t, "tag after the start of the server", projectionTag(t, tenant), &current)
}
