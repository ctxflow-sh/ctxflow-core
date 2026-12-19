//go:build integration

// Package db tests how the server behaves when its database role cannot connect: the health route, a Bearer mutation,
// a cookie read and the ingest answer with an error envelope (never a hang), write nothing, and work again once the
// database is back, with no restart.
package db

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// requestTimeout is the longest a request may take while the database refuses the app role.
	requestTimeout = 15 * time.Second
	// recoveryTimeout is the longest the server may take to recover once the role can log in again.
	recoveryTimeout = 30 * time.Second
	// spanLabel names the span of the ingest case (harness.SpanOf).
	spanLabel = 0xf067
)

// suite is what the cases share: a server that runs as a clone of the app role, so a case can take the database away
// from it without touching the role the other tests of the run use.
type suite struct {
	s    *harness.Server
	role harness.AppRoleClone
	w    *harness.World
}

func TestFaults(t *testing.T) {
	f := &suite{role: harness.NewAppRoleClone(t)}
	f.s = harness.StartServer(t, harness.WithDatabaseURL(f.role.URL))
	f.w = harness.SeedWorld(t, f.s)
	// Safety net: never leave the role refused.
	t.Cleanup(func() { f.role.Allow(t) })

	t.Run("the app role cannot connect to the database while the server runs", func(t *testing.T) {
		for _, c := range []struct {
			name string
			run  func(*testing.T)
		}{
			{"health answers 503 DEGRADED in the envelope while down and 200 again after, with no restart (contract: getHealth)", f.health},
			{"a Bearer mutation fails with a 5xx envelope, persists nothing, and works again after", f.bearerMutation},
			{"a cookie read fails with a 5xx envelope while down and answers again after", f.cookieRead},
			{"ingest answers 503 with retry-after 5 and OTLP status code 14, writes no event, and ingests again after (ingest-ledger.md: 503 temporarily unavailable)", f.ingest},
		} {
			t.Run(c.name, c.run)
		}
	})
}

// down runs request while the role cannot log in and its connections are cut, and checks that it answered in time.
// The role is always allowed again afterwards.
func (f *suite) down(t *testing.T, request func() harness.Resp) harness.Resp {
	t.Helper()
	f.role.Deny(t)
	defer f.role.Allow(t)
	start := time.Now()
	r := request()
	if took := time.Since(start); took > requestTimeout {
		t.Errorf("the request took %v while the database was down, want under %v", took, requestTimeout)
	}
	return r
}

// waitHealthy waits until /api/v1/health answers 200 again, with no restart of the server.
func (f *suite) waitHealthy(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(recoveryTimeout); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if harness.Raw(t, f.s, http.MethodGet, "/api/v1/health", nil, nil).Status == http.StatusOK {
			return
		}
	}
	t.Fatal("the server did not recover after the role could log in")
}

// assert5xxEnvelope checks a server error in the error envelope, whose status is the one of the response.
func assert5xxEnvelope(t *testing.T, r harness.Resp) {
	t.Helper()
	if r.Status < 500 || r.Status > 599 {
		t.Fatalf("status %d, want a 5xx: %s", r.Status, r.Body)
	}
	harness.AssertEnvelope(t, r, r.Status)
}

func (f *suite) ledgerRows(t *testing.T) int {
	return harness.One[int](t, `select count(*)::int from evidence_event where tenant_id = $1`, f.w.A.Tenant.TenantID)
}

func (f *suite) health(t *testing.T) {
	r := f.down(t, func() harness.Resp { return harness.Raw(t, f.s, http.MethodGet, "/api/v1/health", nil, nil) })
	harness.AssertErrorCode(t, r, http.StatusServiceUnavailable, "DEGRADED")
	f.waitHealthy(t)
	after := harness.Raw(t, f.s, http.MethodGet, "/api/v1/health", nil, nil).RequireStatus(t, http.StatusOK)
	body := after.Map(t)
	harness.AssertEqual(t, [2]any{body["status"], body["db"]}, [2]any{"ok", "ok"}, "health after")
}

func (f *suite) bearerMutation(t *testing.T) {
	key := harness.Credential{Bearer: f.w.A.ServiceKeys[harness.RoleAdmin].Secret}
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	name := "faults-" + time.Now().Format("150405.000")
	r := f.down(t, func() harness.Resp {
		return harness.API(t, f.s, key, http.MethodPost, harness.ProjectsPath, map[string]any{"name": name})
	})
	assert5xxEnvelope(t, r)
	f.waitHealthy(t)
	harness.AssertUnchanged(t, tenant, before)
	harness.AssertEqual(t, harness.One[int](t, `select count(*)::int from project where tenant_id = $1 and name = $2`, tenant, name), 0, "projects of the refused call")

	// The server serves again without a restart: the same request now succeeds and reads back.
	created := harness.CreateProject(t, f.s, key, name)
	harness.AssertEqual(t, created.Name, name, "name")
	harness.AssertEqual(t, harness.One[string](t, `select name from project where id = $1`, created.ID), name, "project row")
	harness.Get(t, f.s, key, harness.ProjectsPath+"/"+created.ID).RequireStatus(t, http.StatusOK)
}

func (f *suite) cookieRead(t *testing.T) {
	owner := f.w.A.As(harness.RoleOwner)
	r := f.down(t, func() harness.Resp { return harness.Get(t, f.s, owner, harness.ProjectsPath) })
	assert5xxEnvelope(t, r)
	f.waitHealthy(t)
	harness.Get(t, f.s, owner, harness.ProjectsPath).RequireStatus(t, http.StatusOK)
}

func (f *suite) ingest(t *testing.T) {
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	rowsBefore := f.ledgerRows(t)
	r := f.down(t, func() harness.Resp {
		return harness.PostTraces(t, f.s, f.w.A.IngestKey, harness.SimpleTraceBody("faults", spanLabel))
	})
	harness.AssertEqual(t, r.Status, http.StatusServiceUnavailable, "status")
	harness.AssertEqual(t, r.Header.Get("Retry-After"), "5", "retry-after")
	if !r.IsJSON() {
		t.Errorf("content-type %q is not JSON", r.Header.Get("Content-Type"))
	}
	harness.AssertEqual[any](t, r.Map(t)["code"], float64(14), "OTLP status code")
	f.waitHealthy(t)
	harness.AssertEqual(t, f.ledgerRows(t), rowsBefore, "ledger rows")
	harness.AssertUnchanged(t, tenant, before)

	// After the database is back the same request is accepted and appended to the chain.
	retry := harness.PostTraces(t, f.s, f.w.A.IngestKey, harness.SimpleTraceBody("faults", spanLabel)).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, string(retry.Body), `{"partialSuccess":{}}`, "ingest answer")
	if f.ledgerRows(t) <= rowsBefore {
		t.Error("the retried ingest wrote no event")
	}
	harness.AssertEqual(t, harness.One[int](t, `select count(*)::int from evidence_event where tenant_id = $1 and span_id = $2`, tenant, harness.SpanOf(spanLabel)), 1, "events of the span")
}
