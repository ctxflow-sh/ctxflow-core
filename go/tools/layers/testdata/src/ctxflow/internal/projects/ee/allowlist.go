// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package ee

import (
	"ctxflow/internal/license"
	"ctxflow/internal/platform/api"
)

// Only the wrapper API and the feature-name constants of package license: clean.
func allowed(a *api.API, g license.Gate, p license.TenantPrincipal) {
	license.FeatureRoute(a, license.TestFeature, "/paid")
	license.FeatureOperation(a, license.TestFeature, "op")
	license.FeatureOperation(a, license.OtherFeature, "op")
	license.FeatureSignIn(a, license.TestFeature, "/sign-in")
	var _ license.Organization
	_, _ = g, p
}
