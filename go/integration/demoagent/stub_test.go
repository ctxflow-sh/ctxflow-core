//go:build integration

package demoagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
)

// stubCall is one request the stub of the demo service received.
type stubCall struct {
	Method, Path, Authorization string
	Body                        []byte
}

// stubMode is how the stub answers the project endpoints: "ok", or "get-500", "get-drop", "put-500", "put-drop" for the
// read (GET) or the registration (PUT) that fails with a 500 or by dropping the connection.
type stubMode string

// demoStub is a local HTTP server that speaks the protocol of the demo service. It checks the shared secret and the
// registration it receives.
type demoStub struct {
	URL string

	t      *testing.T
	server *httptest.Server

	mu                           sync.Mutex
	calls                        []stubCall
	chat, needsKey, needsReadKey bool
	mode                         stubMode
}

var projectPath = regexp.MustCompile(`^/v1/projects/[0-9a-f-]{36}$`)

// startStub runs a stub that answers with the shared key; chat is what its health check says.
func startStub(t *testing.T, chat bool) *demoStub {
	t.Helper()
	s := &demoStub{t: t, chat: chat, needsKey: true, needsReadKey: true, mode: "ok"}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	s.URL = s.server.URL
	t.Cleanup(s.server.Close)
	return s
}

// set changes what the stub answers: whether the service needs an ingest key and a read key, and how it fails.
func (s *demoStub) set(needsKey, needsReadKey bool, mode stubMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.needsKey, s.needsReadKey, s.mode = needsKey, needsReadKey, mode
}

// setChat changes what the health check says.
func (s *demoStub) setChat(chat bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chat = chat
}

// reset forgets the calls received so far.
func (s *demoStub) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}

// received lists the calls received so far.
func (s *demoStub) received() []stubCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]stubCall(nil), s.calls...)
}

// writeJSON answers with the JSON text body.
func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// handle answers one request of the core.
func (s *demoStub) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.calls = append(s.calls, stubCall{Method: r.Method, Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Body: raw})
	chat, needsKey, needsReadKey, mode := s.chat, s.needsKey, s.needsReadKey, s.mode
	s.mu.Unlock()

	switch {
	case r.Header.Get("Authorization") != "Bearer "+sharedKey:
		writeJSON(w, http.StatusUnauthorized, `{"error":"unauthorized"}`)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
		writeJSON(w, http.StatusOK, fmt.Sprintf(`{"protocol":1,"chat":%t}`, chat))
	case !projectPath.MatchString(r.URL.Path):
		writeJSON(w, http.StatusNotFound, `{}`)
	default:
		s.project(w, r, raw, needsKey, needsReadKey, mode)
	}
}

// project answers the read and the registration of a project, or fails as the mode says.
func (s *demoStub) project(w http.ResponseWriter, r *http.Request, raw []byte, needsKey, needsReadKey bool, mode stubMode) {
	failing := "get"
	if r.Method != http.MethodGet {
		failing = "put"
	}
	switch {
	case string(mode) == failing+"-drop":
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
		return
	case string(mode) == failing+"-500":
		writeJSON(w, http.StatusInternalServerError, `{"error":"boom"}`)
		return
	case r.Method == http.MethodPut:
		var reg registration
		if err := json.Unmarshal(raw, &reg); err != nil || reg.validate() != nil {
			writeJSON(w, http.StatusBadRequest, `{"error":"bad registration"}`)
			return
		}
	}
	writeJSON(w, http.StatusOK, fmt.Sprintf(`{"registered":true,"needsKey":%t,"needsReadKey":%t}`, needsKey, needsReadKey))
}

// healthCalls lists the health checks the stub got.
func (s *demoStub) healthCalls() []stubCall {
	var out []stubCall
	for _, c := range s.received() {
		if c.Path == "/v1/health" {
			out = append(out, c)
		}
	}
	return out
}

// projectCalls lists the calls to the project endpoints (health left out), as "METHOD /v1/projects/{projectId}".
func (s *demoStub) projectCalls() []string {
	out := []string{}
	for _, c := range s.received() {
		if c.Path != "/v1/health" {
			out = append(out, c.Method+" /v1/projects/{projectId}")
		}
	}
	return out
}
