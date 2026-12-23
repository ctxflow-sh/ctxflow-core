//go:build testbuild

package testbuild

import (
	"net/http"
	"strconv"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// registerLimitRoute adds the count-limit route of the test build. A limit is not a paid feature (the free plan has
// limits too), so this route is not enterprise code.
func registerLimitRoute(a *api.API, ent Entitler) {
	// `?limit=<name>&current=<n>` checks the limit with n items that already exist.
	api.Raw(a, http.MethodGet, "/api/_test/limit", guard.OptionalTenant(),
		func(w http.ResponseWriter, r *http.Request, s guard.SessionTenant) {
			current, err := strconv.ParseInt(r.URL.Query().Get("current"), 10, 64)
			name, known := limits.ParseName(r.URL.Query().Get("limit"))
			if err != nil || !known {
				http.Error(w, "Bad query", http.StatusBadRequest)
				return
			}
			granted, err := ent.Entitlements(r.Context(), s.TenantID)
			if err == nil {
				err = granted.CheckLimit(name, current)
			}
			if err != nil {
				a.WriteError(w, err)
				return
			}
			writeOK(w)
		})
}
