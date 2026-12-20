//go:build integration

package demoagent

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	sharedKey   = "demo-shared-secret-0123456789-abcdef"
	statusPath  = "/api/v1/demo-agent"
	createPath  = "/api/v1/demo-agent/project"
	sessionPath = "/api/v1/demo-agent/session"
)

// suite is what the cases share: a server with the demo agent off, one with it on and its stub, and two organizations.
type suite struct {
	off, on *harness.Server
	stub    *demoStub
	w       *harness.World
}

// serverFor starts a server configured with the demo service at url.
func serverFor(t *testing.T, url, sharedSecret string) *harness.Server {
	t.Helper()
	return harness.StartServer(t, harness.WithEnv("CTXFLOW_DEMO_AGENT_URL", url), harness.WithEnv("CTXFLOW_DEMO_AGENT_SECRET", sharedSecret))
}

// deniedRow is a credential that a route refuses, with the status and the code of the refusal.
type deniedRow struct {
	name   string
	status int
	code   string
}

// TestDemoAgent checks the demo agent: its status, the creation of its project and the embed session.
func TestDemoAgent(t *testing.T) {
	f := &suite{off: harness.StartServer(t)}
	f.w = harness.SeedWorld(t, f.off)
	f.stub = startStub(t, true)
	f.on = serverFor(t, f.stub.URL, sharedKey)

	t.Run("status of the demo agent (instance.demoAgent.get)", f.status)
	t.Run("create the demo project (demoAgent.create)", f.create)
	t.Run("open an embed session (demoAgent.session)", f.session)
}

// denied checks the cases of a route that refuses some credentials: each gets its status and error code and changes nothing
// (and the stub of the service is not called when checkStub is set).
func (f *suite) denied(t *testing.T, path, suffix string, rows []deniedRow, checkStub bool) {
	t.Helper()
	for _, c := range rows {
		t.Run(c.name+" gets "+strconv.Itoa(c.status)+" "+c.code+suffix, func(t *testing.T) {
			before := harness.SnapshotWorld(t, f.w)
			f.stub.reset()
			harness.AssertCode(t, harness.API(t, f.on, harness.CredentialNamed(t, f.w.A, c.name), http.MethodPost, path, map[string]any{}), c.status, c.code)
			if checkStub {
				harness.Equal(t, "calls to the service", f.stub.projectCalls(), []string{})
			}
			before.AssertUnchanged(t, f.w)
		})
	}
}
