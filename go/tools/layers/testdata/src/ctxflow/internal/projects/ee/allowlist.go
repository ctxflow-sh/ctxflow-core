// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package ee

import (
	"ctxflow/internal/license"
	"ctxflow/internal/platform/api"
)

// Only the wrapper API and the feature-name constants of package license: clean.
func allowed(a *api.API, ent license.EntitlementReader, p license.TenantPrincipal) {
	license.FeatureRoute(a, license.TestFeature, "/paid")
	license.FeatureOperation(a, license.TestFeature, "op")
	_, _ = ent, p
}
