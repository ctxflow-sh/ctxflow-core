package entitlements

import "context"

// Entitlements is what a tenant may use.
type Entitlements struct {
	// Plan is the name of the plan.
	Plan string
	// Limits are the effective limits.
	Limits Limits
}

// Service resolves the entitlements of a tenant.
type Service struct {
	limits Limits
}

// NewService returns a Service that applies the configured limits.
func NewService(limits Limits) *Service {
	return &Service{limits: limits}
}

// For returns the entitlements of a tenant. Today every tenant is on the free plan with the configured limits.
// A live license grant (an instance or organization certificate; not ported yet) will replace the plan, its
// features and, for each limit it lists, the configured value.
func (s *Service) For(_ context.Context, _ string) (Entitlements, error) {
	return Entitlements{Plan: "free", Limits: s.limits}, nil
}
