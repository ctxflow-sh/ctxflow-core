// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package ee

import (
	"ctxflow/internal/license"
	"ctxflow/internal/platform/api"
	"ctxflow/internal/platform/jobs"
	"ctxflow/internal/platform/runs"
)

// A file under an ee/ directory is enterprise code even when its name does not say so.
func mount(a *api.API, svc *license.Service, j *jobs.Runner, r *runs.Registry) {
	license.FeatureOperation(a, "feature", "op") // the wrapper is clean
	api.RegisterWire(a, "wire")                  // want `enterprise code registers routes only through license.FeatureRoute or license.FeatureOperation, not api.RegisterWire`
	_ = j.Register("job")                        // want `enterprise code does not register jobs directly \(Register\)`
	r.RegisterKind("kind")                       // want `enterprise code does not register jobs directly \(RegisterKind\)`
	_ = svc.Entitlements("t")                    // want `enterprise code does not read entitlements \(Entitlements\)`
}
