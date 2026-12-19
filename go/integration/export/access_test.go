//go:build integration

package export

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// codes is the error code of each status an export answers with.
var codes = map[int]string{
	http.StatusUnauthorized: "UNAUTHORIZED",
	http.StatusForbidden:    "FORBIDDEN",
	http.StatusNotFound:     "NOT_FOUND",
	http.StatusBadRequest:   "VALIDATION",
}

// accessSuite is a server with two organizations that have data.
type accessSuite struct {
	*suite
	w *harness.World
}

// TestProjectExportAccess checks the roles, the other organization and the invalid input of the export.
func TestProjectExportAccess(t *testing.T) {
	f := &accessSuite{suite: &suite{s: harness.StartServer(t)}}
	f.w = harness.SeedWorld(t, f.s)
	f.ingest(t, f.w.A.Tenant, "f1", 1, "")
	f.ingest(t, f.w.B.Tenant, "f2", 1, "")

	for _, c := range []struct {
		name   string
		status int
	}{
		{"cookie:owner", 200},
		{"cookie:admin", 200},
		{"cookie:member", 403},
		{"cookie:viewer", 403},
		{"service-key:admin", 200},
		{"personal-token:owner", 200},
		{"service-key:member", 403},
		{"service-key:viewer", 403},
		{"ingest-key", 401},
	} {
		t.Run(c.name+" gets "+strconv.Itoa(c.status)+" and an error carries the envelope", func(t *testing.T) { f.role(t, c.name, c.status) })
	}
	for _, name := range []string{"cookie:owner", "cookie:admin", "service-key:admin", "personal-token:owner"} {
		t.Run(name+" on a project of another organization gets 404 NOT_FOUND and changes neither", func(t *testing.T) { f.otherOrganization(t, name) })
	}
	for _, c := range []struct{ name, query string }{
		{"unknown format", "?format=xml"},
		{"csv without type", "?format=csv"},
		{"unknown type", "?format=csv&type=nope"},
		{"type not events or text", "?type=spans"},
	} {
		t.Run(c.name+" gets 400 VALIDATION in the envelope and changes nothing", func(t *testing.T) { f.invalid(t, c.query) })
	}
}

func (f *accessSuite) role(t *testing.T, name string, status int) {
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	res := f.get(t, harness.CredentialNamed(t, f.w.A, name), f.w.A.Tenant.ProjectID, "")
	harness.Equal(t, "status", res.Status, status)
	if status != http.StatusOK {
		assertEnvelope(t, res, status, codes[status])
	} else if got := res.Header.Get("Content-Type"); !strings.Contains(got, "application/x-ndjson") {
		t.Errorf("content-type %q, want application/x-ndjson", got)
	}
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}

func (f *accessSuite) otherOrganization(t *testing.T, name string) {
	a, b := f.w.A.Tenant, f.w.B.Tenant
	before, otherBefore := harness.SnapshotTenant(t, a.TenantID), harness.SnapshotTenant(t, b.TenantID)
	res := f.get(t, harness.CredentialNamed(t, f.w.A, name), b.ProjectID, "")
	assertEnvelope(t, res, http.StatusNotFound, "NOT_FOUND")
	if strings.Contains(string(res.Body), b.EnvironmentID) {
		t.Errorf("the error holds the environment of the other organization: %s", res.Body)
	}
	harness.AssertUnchanged(t, a.TenantID, before)
	harness.AssertUnchanged(t, b.TenantID, otherBefore)
}

func (f *accessSuite) invalid(t *testing.T, query string) {
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	assertEnvelope(t, f.get(t, f.w.A.As(harness.RoleOwner), f.w.A.Tenant.ProjectID, query), http.StatusBadRequest, "VALIDATION")
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}
