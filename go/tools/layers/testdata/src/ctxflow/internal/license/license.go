// Package license is the stub of the license package.
package license

import "ctxflow/internal/platform/api"

// Entitlements is what a request may use.
type Entitlements struct{ Features []string }

// HasFeature is true when the feature is on.
func (e Entitlements) HasFeature(name string) bool { return false }

// Service is the stub of the license service.
type Service struct{}

// Entitlements reads the entitlements of an organization.
func (s *Service) Entitlements(tenant string) Entitlements { return Entitlements{} }

// FeatureRoute is the wrapper that enterprise code registers its paid routes with.
func FeatureRoute(a *api.API, feature, path string) {}

// FeatureOperation is the wrapper that enterprise code registers its paid operations with.
func FeatureOperation(a *api.API, feature, id string) {}

// VerifyCert is a function of the license package that the wrapper does not expose.
func VerifyCert() {}

// StateOf is a function of the license package that the wrapper does not expose.
func StateOf() string { return "" }

// EntitlementReader is the part of the license package that enterprise code may name.
type EntitlementReader interface{ Reader() }

// TenantPrincipal is the principal type of the wrapper.
type TenantPrincipal struct{}

// TestFeature is the feature-name constant of the test build.
const TestFeature = "ctxflow_test_paid_feature"
