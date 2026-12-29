package projects

import (
	"ctxflow/internal/license"
	"ctxflow/internal/platform/api"
)

// Core code is free to read entitlements and to register routes.
func ungated(a *api.API, svc *license.Service) {
	api.Raw(a, "/free")
	_ = svc.Entitlements("t").HasFeature("feature")
}
