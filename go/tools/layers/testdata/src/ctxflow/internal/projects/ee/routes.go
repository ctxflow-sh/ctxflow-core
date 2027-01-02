// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package ee

import (
	"ctxflow/internal/license"
	"ctxflow/internal/limits"
	"ctxflow/internal/platform/api"
	"ctxflow/internal/platform/jobs"
	"ctxflow/internal/platform/runs"
)

// A file under an ee/ directory is enterprise code even when its name does not say so.
func mount(a *api.API, g license.Gate, j *jobs.Runner, r *runs.Registry) {
	license.FeatureOperation(a, "feature", "op") // the wrapper is clean
	api.RegisterWire(a, "wire")                  // want `enterprise code registers routes only through license.FeatureRoute or license.FeatureOperation, not api.RegisterWire`
	_ = j.Register("job")                        // want `enterprise code does not register jobs directly \(Register\)`
	r.RegisterKind("kind")                       // want `enterprise code does not register jobs directly \(RegisterKind\)`
	runs.Register[int, int, int](r, "kind")      // want `enterprise code does not register jobs directly \(Register\)`
	runs.RegisterHistory(r, "kind")              // want `enterprise code does not register jobs directly \(RegisterHistory\)`
	_ = g
}

// A registration taken as a value is a registration.
func asValues(j *jobs.Runner) {
	f := api.Raw                      // want `enterprise code registers routes only through license.FeatureRoute or license.FeatureOperation, not api.Raw`
	reg := j.Register                 // want `enterprise code does not register jobs directly \(Register\)`
	g := runs.Register[int, int, int] // want `enterprise code does not register jobs directly \(Register\)`
	_, _, _ = f, reg, g
}

// Any other identifier of license or limits is a read of entitlements.
func reads() {
	_ = license.StateOf        // want `enterprise code does not read entitlements \(StateOf\)`
	_ = license.OrganizationOf // want `enterprise code does not read entitlements \(OrganizationOf\)`
	var org license.Organization
	_ = org.ID()           // want `enterprise code does not read entitlements \(ID\)`
	_ = license.VerifyCert // want `enterprise code does not read entitlements \(VerifyCert\)`
	_ = limits.Max("x")    // want `enterprise code does not read entitlements \(Max\)`
}

// A constant of the license package that is not a Feature is a read of the package.
func constants() {
	_ = license.OtherName // want `enterprise code does not read entitlements \(OtherName\)`
}
