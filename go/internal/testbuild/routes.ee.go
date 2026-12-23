// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

//go:build testbuild

package testbuild

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// registerPaidRoute adds the paid route of the test build (enterprise code). The license check is the wrapper's: this
// file never reads the entitlements.
func registerPaidRoute(a *api.API, ent Entitler) {
	license.FeatureRoute(a, ent, license.TestFeature, http.MethodGet, "/api/_test/paid-feature", guard.OptionalTenant(),
		func(w http.ResponseWriter, _ *http.Request, _ guard.SessionTenant) {
			writeOK(w)
		})
}
