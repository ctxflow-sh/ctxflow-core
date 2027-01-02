//go:build integration

package sso

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// Deleting the organization removes its connection and domains (once the grace period of the delete is over).
func TestOrganizationDelete(t *testing.T) {
	e, idp := startLicensed(t), harness.NewFakeOIDC(t)
	gone, kept, name := newOrg(t), newOrg(t), newDomain()
	for _, o := range []org{gone, kept} {
		e.save(t, o, body(idp.URL, nil))
	}
	e.publish(t, e.added(t, gone, name))
	e.verify(t, gone, name).RequireStatus(t, http.StatusOK)
	e.added(t, kept, newDomain())
	keptConnection, keptDomains := connectionRows(t, kept), domainRows(t, kept)

	harness.API(t, e.s, gone.cred, http.MethodDelete, "/api/v1/organization", nil).RequireStatus(t, http.StatusOK)
	// The grace period is over (no API route moves the clock).
	harness.Exec(t, `update organization_deletion set requested_at = now() - interval '8 days' where tenant_id = $1`, gone.id)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where tenant_id = $1`, gone.id)
	harness.Exec(t, `update project set deleted_at = now() - interval '8 days' where tenant_id = $1`, gone.id)
	harness.RunTaskUntil(t, e.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from organization where id = $1`, gone.id) == 0
	}, 0)

	harness.Equal(t, "connection of the deleted organization", len(connectionRows(t, gone)), 0)
	harness.Equal(t, "domains of the deleted organization", len(domainRows(t, gone)), 0)
	harness.Equal(t, "connection of the other organization", connectionRows(t, kept), keptConnection)
	harness.Equal(t, "domains of the other organization", domainRows(t, kept), keptDomains)
	// The domain is free again.
	e.publish(t, e.added(t, kept, name))
	e.verify(t, kept, name).RequireStatus(t, http.StatusOK)
}
