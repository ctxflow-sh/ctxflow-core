//go:build testbuild

package testbuild

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

const (
	tasksPrefix = "/api/_test/tasks/"
	runsPrefix  = "/api/_test/runs/"
)

// Register adds the test-only routes to a.
func Register(a *api.API, h Hooks) {
	registerJobRoutes(a, h)
	registerRunRoute(a, h)
	registerPaidRoute(a, h.Gate)
	registerLimitRoute(a, h.Entitler)
	registerOAuthRoutes(a, h)
	registerAlertRoute(a, h.AlertReads)
	registerTXTRoute(a, h.SetTXT)
}

// SlackOrigin is the origin that stands for https://hooks.slack.com (CTXFLOW_TEST_SLACK_ORIGIN), so that a test can
// point Slack at a stub; empty when unset.
func SlackOrigin() string { return strings.TrimRight(os.Getenv("CTXFLOW_TEST_SLACK_ORIGIN"), "/") }

// registerAlertRoute lets a test count the readings of the alert evaluator: the rules of one group share one.
func registerAlertRoute(a *api.API, reads func() int64) {
	api.Raw(a, http.MethodGet, "/api/_test/alerts/group-reads", guard.None(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
			httpserver.WriteJSON(w, http.StatusOK, map[string]int64{"reads": reads()})
		})
}

// registerOAuthRoutes adds the seams of the OAuth tests: a client metadata document served from memory, and a consent
// revoked for any user.
func registerOAuthRoutes(a *api.API, h Hooks) {
	api.Raw(a, http.MethodPost, "/api/_test/cimd-document", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			var body struct {
				ClientID string          `json:"clientId"`
				Document json.RawMessage `json:"document"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body.ClientID == "" || len(body.Document) == 0 {
				writeJSON(w, http.StatusBadRequest, `{"message":"invalid body"}`)
				return
			}
			h.CIMDDocument(body.ClientID, body.Document)
			writeOK(w)
		})
	api.Raw(a, http.MethodPost, "/api/_test/revoke-consent", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			var body struct {
				UserID    string `json:"userId"`
				ConsentID string `json:"consentId"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body.UserID == "" || body.ConsentID == "" {
				writeJSON(w, http.StatusBadRequest, `{"message":"invalid body"}`)
				return
			}
			if err := h.RevokeConsent(r.Context(), body.UserID, body.ConsentID); err != nil {
				a.WriteError(w, err)
				return
			}
			writeOK(w)
		})
}

func registerJobRoutes(a *api.API, h Hooks) {
	api.Raw(a, http.MethodGet, "/api/_test/ping", guard.None(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		})
	// Runs a scheduled task now, so a test does not wait for the next sweep. It runs it twice: a run in progress (a
	// kicked sweep) listed what was due before the request; the second run sees what the test just set up.
	api.Raw(a, http.MethodPost, tasksPrefix+"{name}", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			name, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, tasksPrefix))
			if err != nil {
				writeJSON(w, http.StatusNotFound, `{"message":"unknown task"}`)
				return
			}
			var result json.RawMessage
			for range 2 {
				result, err = h.RunJob(r.Context(), name)
				if errors.Is(err, jobs.ErrUnknown) {
					writeJSON(w, http.StatusNotFound, `{"message":"unknown task"}`)
					return
				}
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, `{"message":"task failed"}`)
					return
				}
			}
			httpserver.WriteJSON(w, http.StatusOK, map[string]any{"result": result})
		})
	// Answers once the kicked purge sweep has finished.
	api.Raw(a, http.MethodPost, "/api/_test/purge/idle", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			if err := h.PurgeIdle(r.Context()); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, `{"message":"purge not idle"}`)
				return
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		})
}

func registerRunRoute(a *api.API, h Hooks) {
	// Runs an execution of a background kind (platform/runs) to its end, without the queue, and answers with its final
	// state. The body names the scope (empty for the instance) and carries the input of the kind.
	api.Raw(a, http.MethodPost, runsPrefix+"{kind}", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			kind, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, runsPrefix))
			var body struct {
				TenantID      string          `json:"tenantId"`
				ProjectID     string          `json:"projectId"`
				EnvironmentID string          `json:"environmentId"`
				Input         json.RawMessage `json:"input"`
			}
			if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
				writeJSON(w, http.StatusBadRequest, `{"message":"invalid body"}`)
				return
			}
			if len(body.Input) == 0 {
				body.Input = json.RawMessage(`{}`)
			}
			execution, err := h.RunExecution(r.Context(), kind, body.TenantID, body.ProjectID, body.EnvironmentID, body.Input)
			if errors.Is(err, runs.ErrUnknownKind) {
				writeJSON(w, http.StatusNotFound, `{"message":"unknown kind"}`)
				return
			}
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, `{"message":"execution failed to run"}`)
				return
			}
			httpserver.WriteJSON(w, http.StatusOK, map[string]any{"execution": execution})
		})
}

func writeOK(w http.ResponseWriter) {
	httpserver.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
