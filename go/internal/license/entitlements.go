package license

import (
	"context"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// FreePlan is the plan of an organization with no license.
const FreePlan = "free"

// EntitlementLicense is the cert behind the entitlements of an organization: whose it is, its plan and its dates.
type EntitlementLicense struct {
	// Scope is instance when the instance cert covers every org, org for the cert of this org.
	Scope Scope
	// Plan is the plan name as written in the cert.
	Plan string
	// State is active, grace or expired (an expired cert gives no features: the plan is free).
	State State
	// Exp is the end of the lease (instance cert) or of the paid period (org cert), in epoch seconds.
	Exp int64
	// SubEnd is the end of the subscription, in epoch seconds.
	SubEnd int64
}

// Entitlements is what a request may use.
type Entitlements struct {
	Plan string
	// Features are the names of the paid features that are on; only names this build knows.
	Features []string
	// Limits is the value of each named limit that has one; a name that is absent has no limit.
	Limits map[string]float64
	// License is the cert the plan comes from, or the expired org cert; nil for none.
	License *EntitlementLicense
}

// grantedEntitlements is what a cert grants.
type grantedEntitlements struct {
	plan     string
	features []string
	// limits is the value of each limit the license sets, nil for no limit; a name that is absent uses the
	// configured value.
	limits  map[string]*int64
	license *EntitlementLicense
}

// licenseInfo is the cert facts the UI shows, with the state at now.
func licenseInfo(p Payload, now, maxSeenNow int64) *EntitlementLicense {
	state, _ := StateOf(&p, now, maxSeenNow)
	return &EntitlementLicense{Scope: p.Scope, Plan: p.Plan, State: state, Exp: p.Exp, SubEnd: p.SubEnd}
}

// isLive is true while a cert still gives its features: active, or grace after exp.
func isLive(p Payload, now, maxSeenNow int64) bool {
	state, _ := StateOf(&p, now, maxSeenNow)
	return state == Active || state == Grace
}

// fromCert is what a live cert grants: its plan, features and limits.
func fromCert(p Payload, now, maxSeenNow int64) *grantedEntitlements {
	return &grantedEntitlements{plan: p.Plan, features: p.Features, limits: p.Limits, license: licenseInfo(p, now, maxSeenNow)}
}

// orgEntry is the cached cert of an organization.
type orgEntry struct {
	at time.Time
	// raw is the cert text as stored; the signature is verified again only when it changes. Nil for no cert.
	raw        *string
	instanceID string
	payload    *Payload
}

// dropOrgCert forgets the cached cert of an org on this node (after a local write).
func (s *Service) dropOrgCert(orgID string) {
	s.mu.Lock()
	delete(s.orgs, orgID)
	s.mu.Unlock()
}

// orgCertOf is the verified org cert of an org (nil for none), read from the database at most every
// CTXFLOW_ENTITLEMENTS_CACHE_SECONDS (60).
func (s *Service) orgCertOf(ctx context.Context, orgID, instanceID string) (*Payload, error) {
	s.mu.Lock()
	hit := s.orgs[orgID]
	s.mu.Unlock()
	if hit != nil && hit.instanceID == instanceID && s.now().Sub(hit.at) < s.cfg.EntitlementsCacheTTL {
		return hit.payload, nil
	}
	var raw *string
	err := db.WithTenant(ctx, s.pool, orgID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		text, found, err := orgCertRaw(ctx, tx, orgID)
		if found {
			raw = &text
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var payload *Payload
	switch {
	case hit != nil && sameRaw(hit.raw, raw) && hit.instanceID == instanceID:
		payload = hit.payload
	case raw == nil:
	default:
		if p, reason := VerifyCert(*raw, s.cfg.Keyring, VerifyContext{InstanceID: instanceID, Scope: ScopeOrg, OrgID: orgID}); reason == "" {
			payload = &p
		}
	}
	s.mu.Lock()
	delete(s.orgs, orgID)
	for len(s.orgs) >= maxCachedOrgs {
		s.evictOldestOrg()
	}
	s.orgs[orgID] = &orgEntry{at: s.now(), raw: raw, instanceID: instanceID, payload: payload}
	s.mu.Unlock()
	return payload, nil
}

// evictOldestOrg removes the entry that was read longest ago; the caller holds the lock.
func (s *Service) evictOldestOrg() {
	var oldest string
	var at time.Time
	for id, e := range s.orgs {
		if oldest == "" || e.at.Before(at) {
			oldest, at = id, e.at
		}
	}
	delete(s.orgs, oldest)
}

// grantOf is the grant of an organization. A live (active or grace) instance cert gives its features and limits to
// every org; else a live cert of this org; else nil (plan free). An expired org cert gives nothing but is still
// reported in license. The caller has already checked the membership of tenantID (or is trusted server code); an
// empty tenantID means none. Beyond that, the instance cert path reads nothing per call (per-node caches).
func (s *Service) grantOf(ctx context.Context, tenantID string) (*grantedEntitlements, error) {
	c, err := s.getLicenseCert(ctx)
	if err != nil {
		return nil, err
	}
	now := s.nowSeconds()
	if c.payload != nil && isLive(*c.payload, now, c.maxSeenNow) {
		return fromCert(*c.payload, now, c.maxSeenNow), nil
	}
	// No instance row: nothing was ever licensed here, so no org cert can be stored.
	if tenantID == "" || c.status.InstanceID == "" {
		return nil, nil
	}
	org, err := s.orgCertOf(ctx, tenantID, c.status.InstanceID)
	if err != nil || org == nil {
		return nil, err
	}
	if isLive(*org, now, c.maxSeenNow) {
		return fromCert(*org, now, c.maxSeenNow), nil
	}
	// Expired: the free plan, with the expired cert still reported.
	return &grantedEntitlements{plan: FreePlan, features: []string{}, license: licenseInfo(*org, now, c.maxSeenNow)}, nil
}

// limitFrom is the effective value of a limit: the grant's when its limits has the name (nil: no limit, even if the
// configuration sets one), else the configured value.
func (s *Service) limitFrom(g *grantedEntitlements, name limits.Name) (float64, bool) {
	if g != nil {
		if v, has := g.limits[string(name)]; has {
			if v == nil {
				return 0, false
			}
			return float64(*v), true
		}
	}
	v, ok := s.cfg.Limits[name]
	return v, ok
}

// effectiveLimits are the effective limits of a grant: every named limit that has a value.
func (s *Service) effectiveLimits(g *grantedEntitlements) map[string]float64 {
	out := map[string]float64{}
	for _, name := range limits.Names() {
		if v, ok := s.limitFrom(g, name); ok {
			out[string(name)] = v
		}
	}
	return out
}

// entitlementsOf is what a grant gives: its plan, the features this build knows, the effective limits.
func (s *Service) entitlementsOf(g *grantedEntitlements) Entitlements {
	if g == nil {
		return Entitlements{Plan: FreePlan, Features: []string{}, Limits: s.effectiveLimits(nil)}
	}
	known := ActiveFeatures()
	features := []string{}
	for _, name := range g.features {
		if slices.ContainsFunc(known, func(f FeatureDef) bool { return f.Name == name }) {
			features = append(features, name)
		}
	}
	return Entitlements{Plan: g.plan, Features: features, Limits: s.effectiveLimits(g), License: g.license}
}

// Entitlements are the entitlements of a tenant (empty: none) with no membership check (trusted server code); no
// grant is the free plan.
func (s *Service) Entitlements(ctx context.Context, tenantID string) (Entitlements, error) {
	g, err := s.grantOf(ctx, tenantID)
	if err != nil {
		return Entitlements{}, err
	}
	return s.entitlementsOf(g), nil
}

// Limits is the effective value of every named limit of an organization that has one (see limits.Source).
func (s *Service) Limits(ctx context.Context, tenantID string) (map[string]float64, error) {
	ent, err := s.Entitlements(ctx, tenantID)
	return ent.Limits, err
}

// OrgLimit is the effective value of one limit of an organization, and false when it has none (see limits.Source).
func (s *Service) OrgLimit(ctx context.Context, tenantID string, name limits.Name) (float64, bool, error) {
	g, err := s.grantOf(ctx, tenantID)
	if err != nil {
		return 0, false, err
	}
	v, ok := s.limitFrom(g, name)
	return v, ok, nil
}

// HasFeature is true when the paid feature is on.
func (e Entitlements) HasFeature(name string) bool { return slices.Contains(e.Features, name) }

// limit is the value of a limit, and false when it has no limit.
func (e Entitlements) limit(name limits.Name) (float64, bool) {
	v, ok := e.Limits[string(name)]
	return v, ok
}

// CheckLimit fails with LIMIT_EXCEEDED when one more would pass a count limit; current is the count that exists. A
// limit below the current use only stops new items. Rate limits (ingest, export) are 429.
func (e Entitlements) CheckLimit(name limits.Name, current int64) error {
	if max, ok := e.limit(name); ok && float64(current) >= max {
		return apierr.NewLimitExceeded(string(name), max)
	}
	return nil
}

// CapToLimit is a default for a setting with a ceiling: value capped at the limit, and the limit itself when value
// is nil ("no end"). Without a limit, value as it is.
func (e Entitlements) CapToLimit(name limits.Name, value *float64) *float64 {
	max, ok := e.limit(name)
	if !ok {
		return value
	}
	if value == nil || *value > max {
		return &max
	}
	return value
}

// CheckCeiling fails with LIMIT_EXCEEDED when value is above the limit (equal passes).
func (e Entitlements) CheckCeiling(name limits.Name, value float64) error {
	if max, ok := e.limit(name); ok && value > max {
		return apierr.NewLimitExceeded(string(name), max)
	}
	return nil
}
