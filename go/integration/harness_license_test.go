//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"testing"
)

// StubRequest is one call the license stub received: its path, the names of the body fields, and the renewal token if any.
type StubRequest struct {
	Path   string   `json:"path"`
	Fields []string `json:"fields"`
	Token  string   `json:"token"`
	// Key is the license key of an activation by key.
	Key string `json:"key"`
}

// LicenseStub is the license-server stub (scripts/license-stub.ts, which the e2e suite shares) running as its own
// process, and its control API.
type LicenseStub struct {
	// BaseURL is the base URL of /v1/activate and /v1/renew.
	BaseURL   string
	Kid       string
	PublicKey string
	// ControlURL is the base URL of the control API (/control/...).
	ControlURL string

	cmd *exec.Cmd
}

// StartLicenseStub starts the stub with a fresh signing key, waits for its ready line and stops it when the test ends.
func StartLicenseStub(t testing.TB) *LicenseStub {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "node", "scripts/license-stub.ts")
	cmd.Dir = RepoRoot
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("license stub: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("license stub: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("license stub exited at start: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	var ready struct {
		Port        int    `json:"port"`
		ControlPort int    `json:"controlPort"`
		Kid         string `json:"kid"`
		PublicKey   string `json:"publicKey"`
	}
	if err := json.Unmarshal(line, &ready); err != nil || ready.Port == 0 {
		t.Fatalf("license stub: bad ready line %q: %v", line, err)
	}
	return &LicenseStub{
		BaseURL:    fmt.Sprintf("http://127.0.0.1:%d", ready.Port),
		Kid:        ready.Kid,
		PublicKey:  ready.PublicKey,
		ControlURL: fmt.Sprintf("http://127.0.0.1:%d", ready.ControlPort),
		cmd:        cmd,
	}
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
	r := do(t, http.MethodGet, l.ControlURL+"/control/requests", nil, nil)
	return Decode[[]StubRequest](t, r)
}
