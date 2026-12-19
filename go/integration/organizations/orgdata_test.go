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

// keyRow is an ingest key with its revocation time.
type keyRow struct {
	ID        string     `db:"id"`
	RevokedAt *time.Time `db:"revoked_at"`
}

func keysOf(t *testing.T, tenantID string) []keyRow {
	t.Helper()
	return harness.Rows[keyRow](t, `select id, revoked_at from api_key where tenant_id = $1 order by id`, tenantID)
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

// deletedAt finds a row by id and returns its deletion time.
func deletedAt(rows []datedRow, id string) *time.Time {
	for _, r := range rows {
		if r.ID == id {
			return r.DeletedAt
		}
	}
	return nil
}

// revokedAt finds a key by id and returns its revocation time.
func revokedAt(rows []keyRow, id string) *time.Time {
	for _, r := range rows {
		if r.ID == id {
			return r.RevokedAt
		}
	}
	return nil
}

// allAt reports whether every deletion time is exactly at.
func allAt(times []*time.Time, at time.Time) bool {
	for _, d := range times {
		if d == nil || !d.Equal(at) {
			return false
		}
	}
	return true
}

func deletionTimes(rows []datedRow) []*time.Time {
	var out []*time.Time
	for _, r := range rows {
		out = append(out, r.DeletedAt)
	}
	return out
}

func revocationTimes(rows []keyRow) []*time.Time {
	var out []*time.Time
	for _, r := range rows {
		out = append(out, r.RevokedAt)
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

// activeOrgs lists the active organization of every session of a user, "null" for none, nulls last.
func activeOrgs(t *testing.T, userID string) []string {
	t.Helper()
	return harness.Rows[string](t, `select coalesce(active_organization_id, 'null') from session where user_id = $1
		order by active_organization_id nulls last`, userID)
}

// jsonRows reads rows as JSON text, to compare two reads of a table.
func jsonRows(t *testing.T, sql string, args ...any) []string {
	t.Helper()
	return harness.Rows[string](t, sql, args...)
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
