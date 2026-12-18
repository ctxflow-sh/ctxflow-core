//go:build testbuild

package testbuild

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Register adds the test-only routes to a.
func Register(a *api.API, ent Entitler) {
	api.Raw(a, http.MethodGet, "/api/_test/ping", guard.None(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		})

	// A paid route: it answers only while the paid feature of the test build is on.
	api.Raw(a, http.MethodGet, "/api/_test/paid-feature", guard.OptionalTenant(),
		func(w http.ResponseWriter, r *http.Request, s guard.SessionTenant) {
			granted, err := ent.Entitlements(r.Context(), s.TenantID)
			if err != nil {
				a.WriteError(w, err)
				return
			}
			if !granted.HasFeature(license.TestFeature) {
				a.WriteError(w, apierr.Of(apierr.LicenseRequired, "", apierr.FeatureData{Code: "feature_not_licensed", Feature: license.TestFeature}))
				return
			}
			writeOK(w)
		})

	// A count-limit route: `?limit=<name>&current=<n>` checks the limit with n items that already exist.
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

func writeOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true}) // the client is gone when this fails; nothing to do
}
