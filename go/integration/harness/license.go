package harness

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/licensestub"
)

// StubRequest is one call the license stub received: its path, the names of the body fields, the renewal token if any
// and, for a version check, the body.
type StubRequest = licensestub.Request

// LicenseStub is the license-server stub (package licensestub, which the e2e suite also runs as a process) running in
// this process, and its control API.
type LicenseStub struct {
	// BaseURL is the base URL of /v1/activate and /v1/renew.
	BaseURL   string
	Kid       string
	PublicKey string
	// ControlURL is the base URL of the control API (/control/...).
	ControlURL string
}

// StartLicenseStub starts the stub with a fresh signing key and stops it when the test ends.
func StartLicenseStub(t testing.TB) *LicenseStub {
	t.Helper()
	stub, err := licensestub.New(0, 0, nil)
	if err != nil {
		t.Fatalf("license stub: %v", err)
	}
	t.Cleanup(stub.Close)
	return &LicenseStub{BaseURL: stub.BaseURL(), Kid: stub.KeyID(), PublicKey: stub.PublicKey(), ControlURL: stub.ControlURL()}
}

// Control POSTs to a control endpoint (/control/...) and returns its JSON answer.
func (l *LicenseStub) Control(t testing.TB, path string, body any) map[string]any {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("stub %s: %v", path, err)
	}
	r := do(t, http.MethodPost, l.ControlURL+path, nil, data)
	if r.Status/100 != 2 {
		t.Fatalf("stub %s -> %d", path, r.Status)
	}
	var out map[string]any
	if err := json.NewDecoder(bytes.NewReader(r.Body)).Decode(&out); err != nil {
		t.Fatalf("stub %s: %v", path, err)
	}
	return out
}

// Requests returns every license call received so far.
func (l *LicenseStub) Requests(t testing.TB) []StubRequest {
	t.Helper()
	return Decode[[]StubRequest](t, do(t, http.MethodGet, l.ControlURL+"/control/requests", nil, nil))
}

// Start starts the license endpoints again after Control("/control/stop"). The stub answers an error when they run
// already, so this is the call that is safe to make before every test.
func (l *LicenseStub) Start(t testing.TB) {
	t.Helper()
	do(t, http.MethodPost, l.ControlURL+"/control/start", nil, []byte("{}"))
}
