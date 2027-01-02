//go:build integration

package organizations

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// orgSuite is what the cases of the organization tests share: a server and an organization of the shared world for
// the cases that only read or are refused.
type orgSuite struct {
	s      *harness.Server
	shared *harness.World
}

func startOrgSuite(t *testing.T) *orgSuite {
	t.Helper()
	s := harness.StartServer(t)
	return &orgSuite{s: s, shared: harness.SeedWorld(t, s)}
}

// ok calls a route and requires 200.
func (f *orgSuite) ok(t *testing.T, cred harness.Credential, method, path string, body any) harness.Resp {
	t.Helper()
	res := harness.API(t, f.s, cred, method, path, body)
	if res.Status != http.StatusOK {
		t.Fatalf("%s %s -> %d: %s", method, path, res.Status, res.Body)
	}
	return res
}

func (f *orgSuite) ingest(t *testing.T, secret string) int {
	t.Helper()
	return harness.PostOneSpan(t, f.s, secret)
}

// sweepOrganization runs the purge sweep until the organization is removed.
func (f *orgSuite) sweepOrganization(t *testing.T, tenantID string) {
	t.Helper()
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return organizationGone(t, tenantID) }, 0)
}

// TestOrganizationLifecycle checks the deletion of an organization: delete, impact, restore, "Delete now" and the sweep.
func TestOrganizationLifecycle(t *testing.T) {
	f := startOrgSuite(t)
	t.Run("delete -> impact, lists, keys -> restore -> delete -> Delete now -> purge sweep", f.lifecycle)
}

// lifecycleState is what the stages of the lifecycle case pass on.
type lifecycleState struct {
	w       *harness.World
	tenant  harness.Tenant
	tid     string
	owner   harness.Credential
	ownerID string
	other   harness.Tenant
	// projectQ is a second project, deleted on its own first.
	projectQ  string
	qDeleted  time.Time
	handKey   string
	handKeyAt time.Time
	invited   string
	bBefore   harness.TenantSnapshot
	otherSnap harness.TenantSnapshot
	marker    markerRow
	members   []string
	apikeys   []string
}

func (f *orgSuite) lifecycle(t *testing.T) {
	st := f.prepareLifecycle(t)
	f.assertLiveImpact(t, st)
	f.deleteOrganization(t, st)
	f.readBackAfterDelete(t, st)
	f.refuseRestore(t, st)
	f.restore(t, st)
	f.readBackAfterRestore(t, st)
	f.deleteAgainAndPurgeNow(t, st)
	f.assertSweep(t, st)
}

// prepareLifecycle seeds a world of its own and the data the case checks: a second organization of the owner, a
// project deleted on its own, a key revoked by hand, an ingested span and a pending invitation.
func (f *orgSuite) prepareLifecycle(t *testing.T) *lifecycleState {
	t.Helper()
	w := harness.SeedWorld(t, f.s)
	a := w.A.Tenant
	st := &lifecycleState{w: w, tenant: a, tid: a.TenantID, owner: cookieOf(w.A, harness.RoleOwner), ownerID: w.A.UserIDs[harness.RoleOwner]}
	st.bBefore = harness.SnapshotTenant(t, w.B.Tenant.TenantID)
	// the owner has a second, newer organization: their session moves to it
	st.other = harness.SeedTenant(t, "org-c")
	harness.SeedMember(t, st.other, harness.MemberOpts{Role: harness.RoleOwner, Email: harness.One[string](t, `select email from "user" where id = $1`, st.ownerID)})

	// data and keys: a second project deleted on its own first, and a key revoked by hand
	created := f.ok(t, st.owner, http.MethodPost, projectsPath, map[string]any{"name": "Deleted Early"})
	created.ValidateContract(t)
	st.projectQ = harness.IDOf(t, created)
	f.ok(t, st.owner, http.MethodDelete, projectsPath+"/"+st.projectQ, nil)
	st.qDeleted = requireTime(t, "the project deleted on its own", deletedAt(t, projectsOf(t, st.tid), st.projectQ))
	keys := fmt.Sprintf("%s/%s/environments/%s/api-keys", projectsPath, a.ProjectID, a.EnvironmentID)
	st.handKey = harness.IDOf(t, f.ok(t, st.owner, http.MethodPost, keys, map[string]any{"name": "hand"}))
	f.ok(t, st.owner, http.MethodPost, keys+"/"+st.handKey+"/revoke", map[string]any{})
	st.handKeyAt = requireTime(t, "the key revoked by hand", deletedAt(t, keysOf(t, st.tid), st.handKey))
	if got := f.ingest(t, w.A.IngestKey); got != http.StatusOK {
		t.Fatalf("ingest -> %d, want 200", got)
	}
	st.invited = harness.IDOf(t, f.ok(t, st.owner, http.MethodPost, authOrg+"/invite-member",
		map[string]any{"email": "invitee-org-lifecycle@example.test", "role": "member"}))
	return st
}

// impactBody is the body of GET /organization/delete-impact and /organization/pending-impact.
type impactBody struct {
	Projects            int            `json:"projects"`
	Environments        int            `json:"environments"`
	ActiveAPIKeys       int            `json:"activeApiKeys"`
	MembersLosingAccess map[string]int `json:"membersLosingAccess"`
	PendingInvitations  int            `json:"pendingInvitations"`
	Spans               int            `json:"spans"`
	LastIngestAt        *string        `json:"lastIngestAt"`
}

var everyRoleOnce = map[string]int{"owner": 1, "admin": 1, "member": 1, "viewer": 1}

func (f *orgSuite) assertLiveImpact(t *testing.T, st *lifecycleState) {
	t.Helper()
	res := f.ok(t, st.owner, http.MethodGet, orgAPI+"/delete-impact", nil)
	res.ValidateContract(t)
	got := harness.Decode[impactBody](t, res)
	if got.Projects != 1 || got.Environments != 1 || got.ActiveAPIKeys != 1 || got.PendingInvitations != 1 {
		t.Errorf("impact %s, want 1 project, 1 environment, 1 active key, 1 pending invitation", res.Body)
	}
	assertSame(t, "members losing access", got.MembersLosingAccess, everyRoleOnce)
	if got.Spans <= 0 || got.LastIngestAt == nil {
		t.Errorf("impact %s, want spans and a last ingest", res.Body)
	}
}

func (f *orgSuite) deleteOrganization(t *testing.T, st *lifecycleState) {
	t.Helper()
	// the owner's sessions before: A and the other organization
	assertSame(t, "the sessions of the owner", sortedCopy(harness.SessionOrganizations(t, st.ownerID)), sortedCopy([]string{st.other.TenantID, st.tid}))
	st.members = harness.Rows[string](t, `select to_jsonb(m)::text from member m where organization_id = $1 order by id`, st.tid)
	st.apikeys = harness.Rows[string](t, `select to_jsonb(a)::text from apikey a where reference_id = $1 order by id`, st.tid)
	st.otherSnap = harness.SnapshotTenant(t, st.other.TenantID)

	res := f.ok(t, st.owner, http.MethodDelete, orgAPI, nil)
	res.ValidateContract(t)
	result := harness.Decode[struct {
		GraceDays            int    `json:"graceDays"`
		ActiveOrganizationID string `json:"activeOrganizationId"`
		PurgeAfter           string `json:"purgeAfter"`
	}](t, res)
	if result.GraceDays != 7 || result.ActiveOrganizationID != st.other.TenantID {
		t.Errorf("delete result %s, want 7 grace days and the other organization active", res.Body)
	}
	markers := markerOf(t, st.tid)
	if len(markers) != 1 || markers[0].RequestedBy == nil || *markers[0].RequestedBy != st.ownerID {
		t.Fatalf("deletion marker %+v, want one requested by the owner", markers)
	}
	st.marker = markers[0]
	purgeAfter, err := time.Parse(time.RFC3339Nano, result.PurgeAfter)
	if err != nil || !purgeAfter.Truncate(time.Millisecond).Equal(st.marker.RequestedAt.Add(7*day).Truncate(time.Millisecond)) {
		t.Errorf("purgeAfter %q, want 7 days after %s", result.PurgeAfter, st.marker.RequestedAt)
	}
	f.assertCascade(t, st)
}

// assertCascade checks what the delete wrote: the live rows take the time of the request, earlier ones keep theirs.
func (f *orgSuite) assertCascade(t *testing.T, st *lifecycleState) {
	t.Helper()
	at := st.marker.RequestedAt
	projects := projectsOf(t, st.tid)
	if got := deletedAt(t, projects, st.tenant.ProjectID); got == nil || !got.Equal(at) {
		t.Errorf("project deleted at %v, want %v", got, at)
	}
	if got := deletedAt(t, projects, st.projectQ); got == nil || !got.Equal(st.qDeleted) {
		t.Errorf("the early project deleted at %v, want %v", got, st.qDeleted)
	}
	if envs := environmentTimes(t, st.tid, st.tenant.ProjectID); !allAt(envs, at) {
		t.Errorf("environments deleted at %v, want %v", envs, at)
	}
	keys := keysOf(t, st.tid)
	if got := deletedAt(t, keys, st.tenant.KeyID); got == nil || !got.Equal(at) {
		t.Errorf("key revoked at %v, want %v", got, at)
	}
	if got := deletedAt(t, keys, st.handKey); got == nil || !got.Equal(st.handKeyAt) {
		t.Errorf("hand-revoked key at %v, want %v", got, st.handKeyAt)
	}
	requested := orgAudit(t, st.tid, "requested")
	if len(requested) != 1 || requested[0].ProjectID != nil || requested[0].RequestedBy == nil || *requested[0].RequestedBy != st.ownerID ||
		requested[0].RequestedAt == nil || !requested[0].RequestedAt.Equal(at) {
		t.Errorf("requested audit %+v, want one organization row at %v by the owner", requested, at)
	}
	f.assertKeptAndMoved(t, st)
}

// assertKeptAndMoved checks what the delete leaves alone and what it moves: invitations cancelled; members, roles and
// service keys kept; the sessions of the organization moved; other organizations unchanged.
func (f *orgSuite) assertKeptAndMoved(t *testing.T, st *lifecycleState) {
	t.Helper()
	if got := harness.One[string](t, `select status from invitation where id = $1`, st.invited); got != "canceled" {
		t.Errorf("invitation status %s, want canceled", got)
	}
	assertSame(t, "members", harness.Rows[string](t, `select to_jsonb(m)::text from member m where organization_id = $1 order by id`, st.tid), st.members)
	assertSame(t, "service keys", harness.Rows[string](t, `select to_jsonb(a)::text from apikey a where reference_id = $1 order by id`, st.tid), st.apikeys)
	// the owner's moved to the other organization, everyone else's cleared
	assertSame(t, "the sessions of the owner", harness.SessionOrganizations(t, st.ownerID), []string{st.other.TenantID, st.other.TenantID})
	for _, role := range []harness.Role{harness.RoleAdmin, harness.RoleMember, harness.RoleViewer} {
		assertSame(t, string(role)+" sessions", harness.SessionOrganizations(t, st.w.A.UserIDs[role]), []string{harness.NoOrganization})
	}
	harness.AssertUnchanged(t, st.w.B.Tenant.TenantID, st.bBefore)
	assertSame(t, "tables changed in the other organization", harness.ChangedTables(st.otherSnap, harness.SnapshotTenant(t, st.other.TenantID)), []string{"session"})
}

func (f *orgSuite) readBackAfterDelete(t *testing.T, st *lifecycleState) {
	t.Helper()
	at := st.marker.RequestedAt
	want := []pendingOrg{{ID: st.tid, RequestedAt: at.UTC().Format(msISO), PurgeAfter: at.Add(7 * day).UTC().Format(msISO)}}
	got := deletedList(t, f.s, st.owner)
	if len(got) != 1 || got[0].Name == "" {
		t.Fatalf("deleted list %+v, want one organization with a name", got)
	}
	want[0].Name = got[0].Name
	assertSame(t, "deleted list", got, want)
	assertSame(t, "deleted list of an admin", deletedList(t, f.s, cookieOf(st.w.A, harness.RoleAdmin)), []pendingOrg{})

	pendingURL := orgAPI + "/pending-impact?organizationId=" + st.tid
	res := f.ok(t, st.owner, http.MethodGet, pendingURL, nil)
	res.ValidateContract(t)
	// "Delete now" takes every project of the organization, the one deleted earlier included (3 + 1 environments)
	pending := harness.Decode[impactBody](t, res)
	if pending.Projects != 2 || pending.Environments != 4 {
		t.Errorf("pending impact %s, want 2 projects and 4 environments", res.Body)
	}
	assertSame(t, "members losing access", pending.MembersLosingAccess, everyRoleOnce)
	assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(st.w.A, harness.RoleAdmin), http.MethodGet, pendingURL, nil), http.StatusForbidden, "FORBIDDEN")
	assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(st.w.B, harness.RoleOwner), http.MethodGet, pendingURL, nil), http.StatusNotFound, "NOT_FOUND")
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleMember} {
		if slices.Contains(organizationIDs(t, f.s, st.w.A.Cookies[role]), st.tid) {
			t.Errorf("the list of organizations of the %s still has the deleted one", role)
		}
	}
	f.assertStaleSession(t, st)
}

// assertStaleSession checks a session that still points at the deleted organization. The delete moves every session,
// so the API cannot reach this state and the case sets it by SQL. The request is refused (403) and the server clears
// the active organization of that session.
func (f *orgSuite) assertStaleSession(t *testing.T, st *lifecycleState) {
	t.Helper()
	viewer := st.w.A.UserIDs[harness.RoleViewer]
	harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2`, st.tid, viewer)
	assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(st.w.A, harness.RoleViewer), http.MethodGet, projectsPath, nil), http.StatusForbidden, "FORBIDDEN")
	assertSame(t, "the viewer sessions", harness.SessionOrganizations(t, viewer), []string{harness.NoOrganization})
	// Deleting it again from such a session: 403 "This organization was deleted", nothing is written (one `requested`
	// row, the marker is the same).
	harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2 and active_organization_id = $3`, st.tid, st.ownerID, st.other.TenantID)
	assertEnvelopeCode(t, harness.API(t, f.s, st.owner, http.MethodDelete, orgAPI, nil), http.StatusForbidden, "FORBIDDEN")
	assertSame(t, "the marker", markerOf(t, st.tid), []markerRow{st.marker})
	// only the session of this request is cleared; the owner's other session still points at it
	assertSame(t, "the sessions of the owner", sortedCopy(harness.SessionOrganizations(t, st.ownerID)), sortedCopy([]string{st.tid, harness.NoOrganization}))
	if got := f.ingest(t, st.w.A.IngestKey); got != http.StatusUnauthorized {
		t.Errorf("ingest in a deleted organization -> %d, want 401", got)
	}
	assertSame(t, "requested audit rows", len(orgAudit(t, st.tid, "requested")), 1)
}

// refuseRestore checks that a non-owner and a stranger cannot restore, and that nothing is written.
func (f *orgSuite) refuseRestore(t *testing.T, st *lifecycleState) {
	t.Helper()
	body := map[string]any{"organizationId": st.tid}
	cancelledBefore := orgAudit(t, st.tid, "cancelled")
	for _, c := range []namedResp{
		{"admin", harness.API(t, f.s, cookieOf(st.w.A, harness.RoleAdmin), http.MethodPost, orgAPI+"/restore", body)},
		{"stranger", harness.API(t, f.s, cookieOf(st.w.B, harness.RoleOwner), http.MethodPost, orgAPI+"/restore", body)},
		{"unknown", harness.API(t, f.s, st.owner, http.MethodPost, orgAPI+"/restore", map[string]any{"organizationId": "org-missing"})},
	} {
		if got := harness.AssertEnvelope(t, c.res, http.StatusForbidden); got.Code != "FORBIDDEN" {
			t.Errorf("restore by %s: code %s, want FORBIDDEN", c.name, got.Code)
		}
	}
	assertSame(t, "the marker", markerOf(t, st.tid), []markerRow{st.marker})
	assertSame(t, "cancelled audit rows", orgAudit(t, st.tid, "cancelled"), cancelledBefore)
}

func (f *orgSuite) restore(t *testing.T, st *lifecycleState) {
	t.Helper()
	sessionsBefore := f.memberSessions(t, st.tid)
	res := f.ok(t, st.owner, http.MethodPost, orgAPI+"/restore", map[string]any{"organizationId": st.tid})
	res.ValidateContract(t)
	assertSame(t, "restore body", harness.Decode[map[string]bool](t, res), map[string]bool{"restored": true})
	if got := markerOf(t, st.tid); len(got) != 0 {
		t.Errorf("the marker is still there: %+v", got)
	}
	projects := projectsOf(t, st.tid)
	if got := deletedAt(t, projects, st.tenant.ProjectID); got != nil {
		t.Errorf("the project is still deleted at %v", got)
	}
	// the project deleted on its own stays deleted
	if got := deletedAt(t, projects, st.projectQ); got == nil || !got.Equal(st.qDeleted) {
		t.Errorf("the early project deleted at %v, want %v", got, st.qDeleted)
	}
	for _, deleted := range environmentTimes(t, st.tid, st.tenant.ProjectID) {
		if deleted != nil {
			t.Errorf("an environment is still deleted at %v", deleted)
		}
	}
	keys := keysOf(t, st.tid)
	if got := deletedAt(t, keys, st.tenant.KeyID); got != nil {
		t.Errorf("the key is still revoked at %v", got)
	}
	if got := deletedAt(t, keys, st.handKey); got == nil || !got.Equal(st.handKeyAt) {
		t.Errorf("hand-revoked key at %v, want %v", got, st.handKeyAt)
	}
	cancelled := orgAudit(t, st.tid, "cancelled")
	if len(cancelled) != 1 || cancelled[0].ProjectID != nil || cancelled[0].RequestedBy == nil || *cancelled[0].RequestedBy != st.ownerID {
		t.Errorf("cancelled audit %+v, want one organization row by the owner", cancelled)
	}
	assertSame(t, "requested audit rows", len(orgAudit(t, st.tid, "requested")), 1)
	// invitations stay cancelled, sessions stay where they moved
	if got := harness.One[string](t, `select status from invitation where id = $1`, st.invited); got != "canceled" {
		t.Errorf("invitation status %s, want canceled", got)
	}
	assertSame(t, "the sessions of the members", f.memberSessions(t, st.tid), sessionsBefore)
}

// memberSessions lists "id:active organization" of the sessions of the members of an organization.
func (f *orgSuite) memberSessions(t *testing.T, tenantID string) []string {
	t.Helper()
	return harness.Rows[string](t, `select id || ':' || coalesce(active_organization_id, '') from session
		where user_id in (select user_id from member where organization_id = $1) order by id`, tenantID)
}

func (f *orgSuite) readBackAfterRestore(t *testing.T, st *lifecycleState) {
	t.Helper()
	assertSame(t, "deleted list", deletedList(t, f.s, st.owner), []pendingOrg{})
	if !slices.Contains(organizationIDs(t, f.s, st.w.A.Cookies[harness.RoleOwner]), st.tid) {
		t.Error("the list of organizations of the owner lacks the restored one")
	}
	if got := f.ingest(t, st.w.A.IngestKey); got != http.StatusOK {
		t.Errorf("ingest after the restore -> %d, want 200", got)
	}
	for _, c := range harness.APICredentials(st.w.A) {
		if c.Credential.Cookie != "" {
			continue
		}
		if res := harness.API(t, f.s, c.Credential, http.MethodGet, projectsPath, nil); res.Status != http.StatusOK {
			t.Errorf("GET /projects with %s -> %d, want 200", c.Name, res.Status)
		}
	}
	f.ok(t, st.owner, http.MethodPost, authOrg+"/set-active", map[string]any{"organizationId": st.tid})
	f.ok(t, st.owner, http.MethodGet, projectsPath+"/"+st.tenant.ProjectID, nil)
	// the early project is still hidden
	assertEnvelopeCode(t, harness.API(t, f.s, st.owner, http.MethodGet, projectsPath+"/"+st.projectQ, nil), http.StatusNotFound, "NOT_FOUND")
	assertEnvelopeCode(t, harness.API(t, f.s, st.owner, http.MethodPost, orgAPI+"/restore", map[string]any{"organizationId": st.tid}), http.StatusNotFound, "NOT_FOUND")
}

// deleteAgainAndPurgeNow deletes again, refuses "Delete now" to a non-owner and a stranger, and expedites it.
func (f *orgSuite) deleteAgainAndPurgeNow(t *testing.T, st *lifecycleState) {
	t.Helper()
	body := map[string]any{"organizationId": st.tid}
	f.ok(t, st.owner, http.MethodDelete, orgAPI, nil)
	assertSame(t, "requested audit rows", len(orgAudit(t, st.tid, "requested")), 2)
	assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(st.w.A, harness.RoleAdmin), http.MethodPost, orgAPI+"/purge", body), http.StatusForbidden, "FORBIDDEN")
	assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(st.w.B, harness.RoleOwner), http.MethodPost, orgAPI+"/purge", body), http.StatusNotFound, "NOT_FOUND")
	assertSame(t, "expedited audit rows", len(orgAudit(t, st.tid, "expedited")), 0)

	purge := f.ok(t, st.owner, http.MethodPost, orgAPI+"/purge", body)
	purge.ValidateContract(t)
	assertSame(t, "purge body", harness.Decode[map[string]bool](t, purge), map[string]bool{"purging": true})
	expedited := orgAudit(t, st.tid, "expedited")
	if len(expedited) != 1 || expedited[0].ProjectID != nil || expedited[0].RequestedBy == nil || *expedited[0].RequestedBy != st.ownerID {
		t.Errorf("expedited audit %+v, want one organization row by the owner", expedited)
	}
	// The purge runs in the background and may finish before this read. Only when the target still exists is the
	// 409 branch exercised; if the sweep won the race the lenient branch runs (404 or 409). The sweep itself is
	// asserted afterwards in any case.
	lateRestore := harness.API(t, f.s, st.owner, http.MethodPost, orgAPI+"/restore", body)
	latePending := deletedList(t, f.s, st.owner)
	if organizationGone(t, st.tid) {
		if lateRestore.Status != http.StatusNotFound && lateRestore.Status != http.StatusConflict {
			t.Errorf("late restore -> %d, want 404 or 409", lateRestore.Status)
		}
		return
	}
	assertEnvelopeCode(t, lateRestore, http.StatusConflict, "CONFLICT")
	if len(latePending) != 1 || latePending[0].ID != st.tid || !latePending[0].Purging {
		t.Errorf("deleted list %+v, want the organization as purging", latePending)
	}
}

// assertSweep runs the sweep and checks that projects go first and the organization last, and that nothing else moves.
func (f *orgSuite) assertSweep(t *testing.T, st *lifecycleState) {
	t.Helper()
	f.sweepOrganization(t, st.tid)
	assertNoRows(t, st.tid, []namedQuery{
		{"project", `select count(*)::int from project where tenant_id = $1`},
		{"environment", `select count(*)::int from environment where tenant_id = $1`},
		{"api_key", `select count(*)::int from api_key where tenant_id = $1`},
		{"organization_deletion", `select count(*)::int from organization_deletion where tenant_id = $1`},
		{"member", `select count(*)::int from member where organization_id = $1`},
		{"invitation", `select count(*)::int from invitation where organization_id = $1`},
	})
	purged := orgAudit(t, st.tid, "purged")
	if len(purged) == 0 || !purged[len(purged)-1].Complete {
		t.Errorf("purged audit %+v, want rows ending complete", purged)
	}
	for _, c := range []struct {
		event string
		want  int
	}{{"requested", 2}, {"cancelled", 1}, {"expedited", 1}} {
		assertSame(t, c.event+" audit rows", len(orgAudit(t, st.tid, c.event)), c.want)
	}
	// users stay; the other organizations are as they were
	assertSame(t, "owner rows", len(harness.Rows[string](t, `select id from "user" where id = $1`, st.ownerID)), 1)
	harness.AssertUnchanged(t, st.w.B.Tenant.TenantID, st.bBefore)
	assertSame(t, "tables changed in the other organization", harness.ChangedTables(st.otherSnap, harness.SnapshotTenant(t, st.other.TenantID)), []string{"session"})
	assertEnvelopeCode(t, harness.API(t, f.s, st.owner, http.MethodPost, orgAPI+"/purge", map[string]any{"organizationId": st.tid}), http.StatusNotFound, "NOT_FOUND")
	assertSame(t, "deleted list", deletedList(t, f.s, st.owner), []pendingOrg{})
}

// TestKeysOfDeletedOrganization checks what a deleted organization does to its service keys and personal tokens.
func TestKeysOfDeletedOrganization(t *testing.T) {
	f := startOrgSuite(t)
	keyCredentials := func(org harness.WorldOrg) []harness.NamedCredential {
		var out []harness.NamedCredential
		for _, c := range harness.APICredentials(org) {
			if c.Credential.Cookie == "" {
				out = append(out, c)
			}
		}
		return out
	}
	assertKeys := func(t *testing.T, org harness.WorldOrg, label string, status int) {
		t.Helper()
		for _, c := range keyCredentials(org) {
			if res := harness.API(t, f.s, c.Credential, http.MethodGet, projectsPath, nil); res.Status != status {
				t.Errorf("%s%s: GET /projects -> %d, want %d: %s", label, c.Name, res.Status, status, res.Body)
			}
		}
	}

	t.Run("service keys and personal tokens answer 401 while the organization is deleted, and work again after the restore", func(t *testing.T) {
		w := harness.SeedWorld(t, f.s)
		owner := cookieOf(w.A, harness.RoleOwner)
		assertKeys(t, w.A, "", http.StatusOK)
		f.ok(t, owner, http.MethodDelete, orgAPI, nil)
		assertKeys(t, w.A, "", http.StatusUnauthorized)
		f.ok(t, owner, http.MethodPost, orgAPI+"/restore", map[string]any{"organizationId": w.A.Tenant.TenantID})
		assertKeys(t, w.A, "restored ", http.StatusOK)
	})

	t.Run("they still answer 401 after the sweep removed the organization", func(t *testing.T) {
		w := harness.SeedWorld(t, f.s)
		owner := cookieOf(w.A, harness.RoleOwner)
		f.ok(t, owner, http.MethodDelete, orgAPI, nil)
		f.ok(t, owner, http.MethodPost, orgAPI+"/purge", map[string]any{"organizationId": w.A.Tenant.TenantID})
		f.sweepOrganization(t, w.A.Tenant.TenantID)
		assertKeys(t, w.A, "purged ", http.StatusUnauthorized)
	})
}

// TestOrganizationDeleteErrors checks the refusals of the organization routes.
func TestOrganizationDeleteErrors(t *testing.T) {
	f := startOrgSuite(t)
	f.refusedToNonOwners(t)
	f.deletedProjectsForbidden(t)
	f.refusedOnLiveOrganizations(t)
	f.validationErrors(t)
	t.Run("a session without an active organization gets 409 NO_ACTIVE_ORGANIZATION on the tenant routes, and empty lists elsewhere", f.noActiveOrganization)
	f.noSession(t)
}

// assertForbidden checks that a call is refused with 403 FORBIDDEN.
func (f *orgSuite) assertForbidden(t *testing.T, label string, cred harness.NamedCredential, method, path string, body any) {
	t.Helper()
	if got := harness.AssertEnvelope(t, harness.API(t, f.s, cred.Credential, method, path, body), http.StatusForbidden); got.Code != "FORBIDDEN" {
		t.Errorf("%s %s: code %s, want FORBIDDEN", label, cred.Name, got.Code)
	}
}

func (f *orgSuite) refusedToNonOwners(t *testing.T) {
	a := f.shared.A
	ownerOnly := []struct {
		name, method, path string
		body               any
	}{
		{"delete", http.MethodDelete, orgAPI, nil},
		{"delete-impact", http.MethodGet, orgAPI + "/delete-impact", nil},
		{"transfer-ownership", http.MethodPost, orgAPI + "/transfer-ownership", map[string]any{"memberId": "x"}},
	}
	for _, c := range ownerOnly {
		t.Run(c.name+": admin, member, viewer and every key get 403 and nothing changes", func(t *testing.T) {
			before := harness.SnapshotTenant(t, a.Tenant.TenantID)
			for _, cred := range harness.APICredentials(a) {
				if cred.Name != "cookie:owner" {
					f.assertForbidden(t, c.name, cred, c.method, c.path, c.body)
				}
			}
			harness.AssertUnchanged(t, a.Tenant.TenantID, before)
			if got := f.ingest(t, a.IngestKey); got != http.StatusOK {
				t.Errorf("ingest -> %d, want 200", got)
			}
		})
	}
}

func (f *orgSuite) deletedProjectsForbidden(t *testing.T) {
	t.Run("deleted-projects: member, viewer and every key get 403", func(t *testing.T) {
		for _, cred := range harness.APICredentials(f.shared.A) {
			if cred.Name != "cookie:owner" && cred.Name != "cookie:admin" {
				f.assertForbidden(t, "deleted-projects", cred, http.MethodGet, orgAPI+"/deleted-projects", nil)
			}
		}
	})
}

// refusedOnLiveOrganizations checks restore, purge and pending-impact on organizations that are not pending deletion.
func (f *orgSuite) refusedOnLiveOrganizations(t *testing.T) {
	a, b := f.shared.A, f.shared.B
	ownerA := cookieOf(a, harness.RoleOwner)
	t.Run("restore: a non-owner gets 403 before the marker is looked at, the owner gets 404 on a live organization", func(t *testing.T) {
		before := harness.SnapshotTenant(t, a.Tenant.TenantID)
		body := map[string]any{"organizationId": a.Tenant.TenantID}
		assertEnvelopeCode(t, harness.API(t, f.s, cookieOf(a, harness.RoleAdmin), http.MethodPost, orgAPI+"/restore", body), http.StatusForbidden, "FORBIDDEN")
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodPost, orgAPI+"/restore", body), http.StatusNotFound, "NOT_FOUND")
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodPost, orgAPI+"/purge", body), http.StatusNotFound, "NOT_FOUND")
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodGet, orgAPI+"/pending-impact?organizationId="+a.Tenant.TenantID, nil), http.StatusNotFound, "NOT_FOUND")
		harness.AssertUnchanged(t, a.Tenant.TenantID, before)
	})
	t.Run("another organization's id in the body or the query changes nothing in either organization", func(t *testing.T) {
		before := snapshotsOf(t, f.shared)
		body := map[string]any{"organizationId": b.Tenant.TenantID}
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodPost, orgAPI+"/restore", body), http.StatusForbidden, "FORBIDDEN")
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodPost, orgAPI+"/purge", body), http.StatusNotFound, "NOT_FOUND")
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodGet, orgAPI+"/pending-impact?organizationId="+b.Tenant.TenantID, nil), http.StatusNotFound, "NOT_FOUND")
		assertBothUnchanged(t, f.shared, before)
	})
}

func (f *orgSuite) validationErrors(t *testing.T) {
	a := f.shared.A
	ownerA := cookieOf(a, harness.RoleOwner)
	validation := []struct {
		name, path string
		body       map[string]any
	}{
		{"restore: missing organizationId", orgAPI + "/restore", map[string]any{}},
		{"restore: empty organizationId", orgAPI + "/restore", map[string]any{"organizationId": ""}},
		{"purge: missing organizationId", orgAPI + "/purge", map[string]any{}},
		{"purge: wrong type", orgAPI + "/purge", map[string]any{"organizationId": 5}},
		{"transfer: missing memberId", orgAPI + "/transfer-ownership", map[string]any{}},
		{"transfer: empty memberId", orgAPI + "/transfer-ownership", map[string]any{"memberId": ""}},
	}
	for _, c := range validation {
		t.Run(c.name+" answers 400 VALIDATION and changes nothing", func(t *testing.T) {
			before := harness.SnapshotTenant(t, a.Tenant.TenantID)
			assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodPost, c.path, c.body), http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, a.Tenant.TenantID, before)
		})
	}
	t.Run("pending-impact without the query parameter answers 400 VALIDATION", func(t *testing.T) {
		assertEnvelopeCode(t, harness.API(t, f.s, ownerA, http.MethodGet, orgAPI+"/pending-impact", nil), http.StatusBadRequest, "VALIDATION")
	})
}

func (f *orgSuite) noActiveOrganization(t *testing.T) {
	user := harness.SeedUser(t)
	c := cookie(user.Cookie)
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodDelete, orgAPI, nil},
		{http.MethodGet, orgAPI + "/delete-impact", nil},
		{http.MethodGet, orgAPI + "/deleted-projects", nil},
		{http.MethodPost, orgAPI + "/transfer-ownership", map[string]any{"memberId": "x"}},
	} {
		if got := harness.AssertEnvelope(t, harness.API(t, f.s, c, r.method, r.path, r.body), http.StatusConflict); got.Code != "NO_ACTIVE_ORGANIZATION" {
			t.Errorf("%s %s: code %s, want NO_ACTIVE_ORGANIZATION", r.method, r.path, got.Code)
		}
	}
	assertSame(t, "deleted list", deletedList(t, f.s, c), []pendingOrg{})
	impact := f.ok(t, c, http.MethodGet, "/api/v1/account/delete-impact", nil)
	impact.ValidateContract(t)
	if got := harness.Decode[struct {
		BlockedBy []any `json:"blockedBy"`
	}](t, impact); len(got.BlockedBy) != 0 {
		t.Errorf("blockedBy %v, want none", got.BlockedBy)
	}
}

func (f *orgSuite) noSession(t *testing.T) {
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, orgAPI + "/deleted", nil},
		{http.MethodGet, orgAPI + "/deleted-projects", nil},
		{http.MethodGet, orgAPI + "/delete-impact", nil},
		{http.MethodGet, orgAPI + "/pending-impact?organizationId=x", nil},
		{http.MethodGet, "/api/v1/account/delete-impact", nil},
		{http.MethodDelete, orgAPI, nil},
		{http.MethodPost, orgAPI + "/restore", map[string]any{"organizationId": "x"}},
		{http.MethodPost, orgAPI + "/purge", map[string]any{"organizationId": "x"}},
		{http.MethodPost, orgAPI + "/transfer-ownership", map[string]any{"memberId": "x"}},
	} {
		t.Run(fmt.Sprintf("%s %s without a session answers 401", c.method, c.path), func(t *testing.T) {
			assertEnvelopeCode(t, harness.API(t, f.s, harness.Anonymous, c.method, c.path, c.body), http.StatusUnauthorized, "UNAUTHORIZED")
		})
	}
}
