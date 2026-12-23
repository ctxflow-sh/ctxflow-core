// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package projects

import (
	"ctxflow/internal/license"
	"ctxflow/internal/platform/api"
	"ctxflow/internal/platform/jobs"
)

type entitler interface {
	Entitlements(tenant string) license.Entitlements // want `enterprise code does not read entitlements \(Entitlements\)`
}

func gated(a *api.API, svc *license.Service, ent entitler, r *jobs.Runner) { // want `enterprise code does not read entitlements \(Service\)`
	license.FeatureRoute(a, "feature", "/paid") // the wrapper is the one way to mount a paid route
	api.Raw(a, "/paid")                         // want `enterprise code registers routes only through license.FeatureRoute or license.FeatureOperation, not api.Raw`
	api.Register(a, "paid")                     // want `not api.Register`
	_ = r.Register("job")                       // want `enterprise code does not register jobs directly \(Register\)`
	granted := svc.Entitlements("t")            // want `enterprise code does not read entitlements \(Entitlements\)`
	_ = granted.HasFeature("feature")           // want `enterprise code does not read entitlements \(HasFeature\)`
	_ = granted.Features                        // want `enterprise code does not read entitlements \(Features\)`
	_ = license.VerifyCert                      // want `enterprise code does not read entitlements \(VerifyCert\)`
	_ = ent.Entitlements("t")                   // want `enterprise code does not read entitlements \(Entitlements\)`
}
