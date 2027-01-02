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
func FeatureRoute(a *api.API, feature Feature, path string) {}

// FeatureOperation is the wrapper that enterprise code registers its paid operations with.
func FeatureOperation(a *api.API, feature Feature, id string) {}

// FeatureSignIn is the wrapper of the paid routes without a session.
func FeatureSignIn(a *api.API, feature Feature, path string) {}

// Organization is what the core hands to a sign-in.
type Organization struct{ id string }

// OrganizationOf builds an organization: core only.
func OrganizationOf(id string) Organization { return Organization{id: id} }

// ID is the id of the organization: core only.
func (o Organization) ID() string { return o.id }

// VerifyCert is a function of the license package that the wrapper does not expose.
func VerifyCert() {}

// StateOf is a function of the license package that the wrapper does not expose.
func StateOf() string { return "" }

// OtherName is a constant of the license package that is not a Feature.
const OtherName = "other"

// TenantPrincipal is the principal type of the wrapper.
type TenantPrincipal struct{}

// TestFeature is the feature-name constant of the test build.
const TestFeature Feature = "ctxflow_test_paid_feature"

// Feature is the type of a feature name.
type Feature string

// OtherFeature is another feature-name constant: any constant of type Feature is allowed.
const OtherFeature Feature = "other"

// Gate is what the wrappers take.
type Gate struct{}

// Version is a constant that is not a feature name.
const Version = "1"
