//go:build integration

package organizations

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	day = 24 * time.Hour
	// msISO is the format of a JavaScript toISOString: UTC, millisecond precision.
	msISO = "2006-01-02T15:04:05.000Z"
)

// datedRow is a project or an environment with its deletion time.
type datedRow struct {
	ID        string     `db:"id"`
	ProjectID string     `db:"project_id"`
	DeletedAt *time.Time `db:"deleted_at"`
}

func projectsOf(t *testing.T, tenantID string) []datedRow {
	t.Helper()
	return harness.Rows[datedRow](t, `select id, id as project_id, deleted_at from project where tenant_id = $1 order by id`, tenantID)
}

func envsOf(t *testing.T, tenantID string) []datedRow {
	t.Helper()
	return harness.Rows[datedRow](t, `select id, project_id, deleted_at from environment where tenant_id = $1 order by id`, tenantID)
}

// keysOf lists the ingest keys of an organization; DeletedAt holds the revocation time.
func keysOf(t *testing.T, tenantID string) []datedRow {
	t.Helper()
	return harness.Rows[datedRow](t, `select id, id as project_id, revoked_at as deleted_at from api_key where tenant_id = $1 order by id`, tenantID)
}

// markerRow is the organization_deletion row of an organization.
type markerRow struct {
	RequestedAt time.Time `db:"requested_at"`
	RequestedBy *string   `db:"requested_by"`
}

// markerOf returns the deletion marker of an organization: no row when it is not pending deletion.
func markerOf(t *testing.T, tenantID string) []markerRow {
	t.Helper()
	return harness.Rows[markerRow](t, `select requested_at, requested_by from organization_deletion where tenant_id = $1`, tenantID)
}

// deletedAt finds a row (a project, an environment or a key, whose revocation time is the deletion time) by id and
// returns its deletion time (nil when it is live). It fails the test when the row is
// missing.
func deletedAt(t *testing.T, rows []datedRow, id string) *time.Time {
	t.Helper()
	return harness.Find(t, rows, "row "+id, func(r datedRow) bool { return r.ID == id }).DeletedAt
}

// requireTime fails the test when a time is nil and returns it otherwise.
func requireTime(t *testing.T, what string, at *time.Time) time.Time {
	t.Helper()
	if at == nil {
		t.Fatalf("%s: no time", what)
	}
	return *at
}

// environmentTimes returns the deletion times of the environments of a project and fails when it has none.
func environmentTimes(t *testing.T, tenantID, projectID string) []*time.Time {
	t.Helper()
	var out []*time.Time
	for _, e := range envsOf(t, tenantID) {
		if e.ProjectID == projectID {
			out = append(out, e.DeletedAt)
		}
	}
	if len(out) == 0 {
		t.Fatalf("project %s has no environment", projectID)
	}
	return out
}

// allAt reports whether there is at least one time and every one is exactly at.
func allAt(times []*time.Time, at time.Time) bool {
	for _, d := range times {
		if d == nil || !d.Equal(at) {
			return false
		}
	}
	return len(times) > 0
}

func deletionTimes(rows []datedRow) []*time.Time {
	var out []*time.Time
	for _, r := range rows {
		out = append(out, r.DeletedAt)
	}
	return out
}

// auditRow is a row of the purge audit of an organization.
type auditRow struct {
	Event       string     `db:"event"`
	ProjectID   *string    `db:"project_id"`
	RequestedBy *string    `db:"requested_by"`
	RequestedAt *time.Time `db:"requested_at"`
	Complete    bool       `db:"complete"`
}

// orgAudit lists the audit rows of an organization for an event, oldest first.
func orgAudit(t *testing.T, tenantID, event string) []auditRow {
	t.Helper()
	return harness.Rows[auditRow](t, `select event, project_id, requested_by, requested_at, complete from purge_audit
		where tenant_id = $1 and scope = 'organization' and event = $2 order by coalesce(purged_at, requested_at)`, tenantID, event)
}

// pendingOrg is an item of GET /organization/deleted.
type pendingOrg struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	RequestedAt string `json:"requestedAt"`
	PurgeAfter  string `json:"purgeAfter"`
	Purging     bool   `json:"purging"`
}

// deletedList reads the organizations pending deletion that the caller may restore.
func deletedList(t *testing.T, s *harness.Server, cred harness.Credential) []pendingOrg {
	t.Helper()
	res := harness.Get(t, s, cred, orgAPI+"/deleted")
	if res.Status != http.StatusOK {
		t.Fatalf("GET /organization/deleted -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	return harness.Decode[[]pendingOrg](t, res)
}

// organizationIDs lists the organizations the session belongs to.
func organizationIDs(t *testing.T, s *harness.Server, cookieValue string) []string {
	t.Helper()
	res := harness.Get(t, s, cookie(cookieValue), authOrg+"/list")
	var ids []string
	for _, o := range harness.Decode[[]struct {
		ID string `json:"id"`
	}](t, res) {
		ids = append(ids, o.ID)
	}
	return ids
}

// organizationGone reports whether the organization row was removed.
func organizationGone(t *testing.T, tenantID string) bool {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from organization where id = $1`, tenantID) == 0
}
