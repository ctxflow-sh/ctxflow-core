package harness

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// Project is a project as the API returns it.
type Project struct {
	ID                string  `json:"id"`
	TenantID          string  `json:"tenantId"`
	Name              string  `json:"name"`
	Slug              string  `json:"slug"`
	CreatedAt         string  `json:"createdAt"`
	Kind              string  `json:"kind"`
	StoreText         bool    `json:"storeText"`
	TextRetentionDays int     `json:"textRetentionDays"`
	DeletedAt         *string `json:"deletedAt"`
}

// Environment is an environment as the API returns it.
type Environment struct {
	ID                  string         `json:"id"`
	TenantID            string         `json:"tenantId"`
	ProjectID           string         `json:"projectId"`
	Name                string         `json:"name"`
	Slug                string         `json:"slug"`
	CreatedAt           string         `json:"createdAt"`
	IgnoredAttributes   map[string]any `json:"ignoredAttributes"`
	DeletedAt           *string        `json:"deletedAt"`
	LedgerRetentionDays *int           `json:"ledgerRetentionDays"`
}

// ProjectsPath is the collection of projects.
const ProjectsPath = "/api/v1/projects"

// ListedProjectIDs lists the ids of the projects in the answer of GET ProjectsPath, checked against the contract.
func ListedProjectIDs(t testing.TB, r Resp) []string {
	t.Helper()
	return Pluck(OK[[]Project](t, r), func(p Project) string { return p.ID })
}

// CreateProject creates a project through the API as cred, checks the response against the contract and returns it.
func CreateProject(t testing.TB, s *Server, cred Credential, name string) Project {
	t.Helper()
	return OK[Project](t, API(t, s, cred, http.MethodPost, ProjectsPath, map[string]any{"name": name}))
}

// MintAPIKey creates an ingest key of an environment through the API as cred.
func MintAPIKey(t testing.TB, s *Server, cred Credential, projectID, environmentID, name string) MintedSecret {
	t.Helper()
	path := fmt.Sprintf("%s/%s/environments/%s/api-keys", ProjectsPath, projectID, environmentID)
	return OK[MintedSecret](t, API(t, s, cred, http.MethodPost, path, map[string]any{"name": name}))
}

// ProjectRow is a row of the project table.
type ProjectRow struct {
	ID                string     `db:"id"`
	TenantID          string     `db:"tenant_id"`
	Name              string     `db:"name"`
	Slug              string     `db:"slug"`
	Kind              string     `db:"kind"`
	StoreText         bool       `db:"store_text"`
	TextRetentionDays int        `db:"text_retention_days"`
	CreatedAt         time.Time  `db:"created_at"`
	DeletedAt         *time.Time `db:"deleted_at"`
}

// FindProjectRow reads a project row as the superuser; ok is false when the row does not exist.
func FindProjectRow(t testing.TB, id string) (row ProjectRow, ok bool) {
	t.Helper()
	rows := Rows[ProjectRow](t, `select id, tenant_id, name, slug, kind, store_text, text_retention_days, created_at, deleted_at
		from project where id = $1`, id)
	if len(rows) == 0 {
		return ProjectRow{}, false
	}
	return rows[0], true
}

// ProjectRowOf reads a project row as the superuser and fails the test when it does not exist.
func ProjectRowOf(t testing.TB, id string) ProjectRow {
	t.Helper()
	row, ok := FindProjectRow(t, id)
	if !ok {
		t.Fatalf("no project row %s", id)
	}
	return row
}

// EnvRow is a row of the environment table.
type EnvRow struct {
	ID                  string         `db:"id"`
	Name                string         `db:"name"`
	Slug                string         `db:"slug"`
	TenantID            string         `db:"tenant_id"`
	ProjectID           string         `db:"project_id"`
	CreatedAt           time.Time      `db:"created_at"`
	DeletedAt           *time.Time     `db:"deleted_at"`
	LedgerRetentionDays *int           `db:"ledger_retention_days"`
	IgnoredAttributes   map[string]any `db:"ignored_attributes"`
}

const envColumns = `id, name, slug, tenant_id, project_id, created_at, deleted_at, ledger_retention_days, ignored_attributes`

// FindEnvRow reads an environment row as the superuser; ok is false when the row does not exist.
func FindEnvRow(t testing.TB, id string) (row EnvRow, ok bool) {
	t.Helper()
	rows := Rows[EnvRow](t, `select `+envColumns+` from environment where id = $1`, id)
	if len(rows) == 0 {
		return EnvRow{}, false
	}
	return rows[0], true
}

// EnvRowsOf lists the environment rows of a project, oldest first.
func EnvRowsOf(t testing.TB, projectID string) []EnvRow {
	t.Helper()
	return Rows[EnvRow](t, `select `+envColumns+` from environment where project_id = $1 order by created_at, id`, projectID)
}

// EnvRowOf reads an environment row as the superuser and fails the test when it does not exist.
func EnvRowOf(t testing.TB, id string) EnvRow {
	t.Helper()
	row, ok := FindEnvRow(t, id)
	if !ok {
		t.Fatalf("no environment row %s", id)
	}
	return row
}

// KeyRow is a row of the api_key table.
type KeyRow struct {
	ID            string     `db:"id"`
	EnvironmentID string     `db:"environment_id"`
	RevokedAt     *time.Time `db:"revoked_at"`
}

// KeyRowsOf lists the ingest keys of a project (environmentID empty) or of one of its environments, by id.
func KeyRowsOf(t testing.TB, projectID, environmentID string) []KeyRow {
	t.Helper()
	return Rows[KeyRow](t, `select id, environment_id, revoked_at from api_key
		where project_id = $1 and ($2 = '' or environment_id = $2) order by id`, projectID, environmentID)
}

// AuditRow is a row of the purge_audit table.
type AuditRow struct {
	Event         string         `db:"event"`
	Scope         string         `db:"scope"`
	ProjectID     *string        `db:"project_id"`
	EnvironmentID *string        `db:"environment_id"`
	RequestedBy   *string        `db:"requested_by"`
	RequestedAt   *time.Time     `db:"requested_at"`
	PurgedAt      *time.Time     `db:"purged_at"`
	Complete      bool           `db:"complete"`
	RowCounts     map[string]int `db:"row_counts"`
}

// AuditFilter picks purge_audit rows: a field left empty matches any value.
type AuditFilter struct {
	TenantID, ProjectID, EnvironmentID, Scope, Event string
}

// PurgeAuditRows lists the purge_audit rows that match f, in the order they happened (a purged row by its purge time).
func PurgeAuditRows(t testing.TB, f AuditFilter) []AuditRow {
	t.Helper()
	return Rows[AuditRow](t, `select event, scope, project_id, environment_id, requested_by, requested_at, purged_at, complete, row_counts
		from purge_audit
		where ($1 = '' or tenant_id = $1) and ($2 = '' or project_id = $2) and ($3 = '' or environment_id = $3)
			and ($4 = '' or scope = $4) and ($5 = '' or event = $5)
		order by coalesce(purged_at, requested_at), id`, f.TenantID, f.ProjectID, f.EnvironmentID, f.Scope, f.Event)
}

// PurgeAudit lists the purge_audit rows of an event of a project (environmentID empty) or of one environment.
func PurgeAudit(t testing.TB, projectID, environmentID, event string) []AuditRow {
	t.Helper()
	return PurgeAuditRows(t, AuditFilter{ProjectID: projectID, EnvironmentID: environmentID, Event: event})
}

// TenantPurgeAudit lists the purge_audit rows of an event of a tenant, whatever their scope, project or environment.
func TenantPurgeAudit(t testing.TB, tenantID, event string) []AuditRow {
	t.Helper()
	return PurgeAuditRows(t, AuditFilter{TenantID: tenantID, Event: event})
}

// DeleteImpact is what a delete or a pending deletion would remove (purge.DeleteImpact).
type DeleteImpact struct {
	Projects      *int    `json:"projects"`
	Environments  *int    `json:"environments"`
	Spans         int     `json:"spans"`
	ActiveAPIKeys int     `json:"activeApiKeys"`
	LastIngestAt  *string `json:"lastIngestAt"`
}

// DeleteResult is the answer of a delete: the grace period and when the purge may start.
type DeleteResult struct {
	GraceDays  int    `json:"graceDays"`
	PurgeAfter string `json:"purgeAfter"`
}

// PendingDeletion is an environment waiting to be purged.
type PendingDeletion struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	DeletedAt  string `json:"deletedAt"`
	PurgeAfter string `json:"purgeAfter"`
	Purging    bool   `json:"purging"`
}

// GraceDays is the grace period of a deletion, in days.
const GraceDays = 7

// GraceMillis is GraceDays in milliseconds.
const GraceMillis = GraceDays * 24 * 60 * 60 * 1000

// GetImpact reads a delete-impact or pending-impact route as cred and checks the body against the contract.
func GetImpact(t testing.TB, s *Server, cred Credential, route string) DeleteImpact {
	t.Helper()
	return OK[DeleteImpact](t, Get(t, s, cred, route))
}

// ListPending reads the deleted environments of a project that wait for their purge, as cred.
func ListPending(t testing.TB, s *Server, cred Credential, projectID string) []PendingDeletion {
	t.Helper()
	return OK[[]PendingDeletion](t, Get(t, s, cred, ProjectsPath+"/"+projectID+"/deleted-environments"))
}

// KeyRevokedAt is the revoked_at of an ingest key of a project (environmentID empty: any environment); nil when the key
// is active. The test fails when the key does not exist.
func KeyRevokedAt(t testing.TB, projectID, environmentID, keyID string) *time.Time {
	t.Helper()
	return Find(t, KeyRowsOf(t, projectID, environmentID), "api_key "+keyID, func(k KeyRow) bool { return k.ID == keyID }).RevokedAt
}

// PurgeAuditCount is the number of purge_audit rows of a tenant.
func PurgeAuditCount(t testing.TB, tenantID string) int {
	t.Helper()
	return One[int](t, `select count(*)::int from purge_audit where tenant_id = $1`, tenantID)
}
