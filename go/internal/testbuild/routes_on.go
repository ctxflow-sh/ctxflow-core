//go:build testbuild

package testbuild

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// Register adds the test-only routes to a.
func Register(a *api.API) {
	api.Raw(a, http.MethodGet, "/api/_test/ping", guard.None(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
}
