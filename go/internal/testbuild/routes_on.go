//go:build testbuild

package testbuild

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
)

const tasksPrefix = "/api/_test/tasks/"

// Register adds the test-only routes to a.
func Register(a *api.API, h Hooks) {
	api.Raw(a, http.MethodGet, "/api/_test/ping", guard.None(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		})
	// Runs a scheduled task now, so a test does not wait for the minute cron. It runs it twice: a run in progress (the
	// cron, a kicked sweep) listed what was due before the request; the second run sees what the test just set up.
	api.Raw(a, http.MethodPost, tasksPrefix+"{name}", guard.None(),
		func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
			name, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, tasksPrefix))
			if err != nil {
				writeJSON(w, http.StatusNotFound, `{"message":"unknown task"}`)
				return
			}
			for range 2 {
				err := h.RunJob(r.Context(), name)
				if errors.Is(err, jobs.ErrUnknown) {
					writeJSON(w, http.StatusNotFound, `{"message":"unknown task"}`)
					return
				}
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, `{"message":"task failed"}`)
					return
				}
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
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

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
