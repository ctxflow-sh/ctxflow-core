package license

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// FreePlan is the plan of an organization with no license.
const FreePlan = "free"

// EntitlementLicense is the cert behind the entitlements of an organization: whose it is, its plan and its dates.
type EntitlementLicense struct {
	// Scope is org for the cert of this org (also when the instance cert adds to it), else instance.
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
	// License is the cert the plan comes from, or the expired org cert when no cert is live; nil for none.
	License *EntitlementLicense
}

// grantedEntitlements is what the certs of an organization grant.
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

// sumGrants is what two live certs grant together: the features of both and the limits of both, where a name that
// org sets (also to no limit) wins over instance. Plan and license are org's. A nil instance gives org as it is.
func sumGrants(instance, org *grantedEntitlements) *grantedEntitlements {
	if instance == nil {
		return org
	}
	sum := *org
	sum.features = slices.Concat(instance.features, org.features)
	sum.limits = map[string]*int64{}
	maps.Copy(sum.limits, instance.limits)
	maps.Copy(sum.limits, org.limits)
	return &sum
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

// grantOf is the grant of an organization: the sum of the live (active or grace) instance cert, which applies to
// every org, and the live cert of this org (see sumGrants); nil when neither is live (plan free). An expired org cert
// gives nothing and is reported in license only when the instance cert is not live either. The caller has already
// checked the membership of tenantID (or is trusted server code); an empty tenantID means none. The instance cert and
// the org cert are read through per-node caches.
func (s *Service) grantOf(ctx context.Context, tenantID string) (*grantedEntitlements, error) {
	c, err := s.getLicenseCert(ctx)
	if err != nil {
		return nil, err
	}
	now := s.nowSeconds()
	var instance *grantedEntitlements
	if c.payload != nil && isLive(*c.payload, now, c.maxSeenNow) {
		instance = fromCert(*c.payload, now, c.maxSeenNow)
	}
	if tenantID == "" {
		return instance, nil
	}
	org, err := s.orgCertOf(ctx, tenantID, c.status.InstanceID)
	switch {
	case err != nil:
		return nil, err
	case org != nil && isLive(*org, now, c.maxSeenNow):
		return sumGrants(instance, fromCert(*org, now, c.maxSeenNow)), nil
	case org == nil || instance != nil:
		return instance, nil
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

// entitlementsOf is what a grant gives: its plan, the features this build knows (each once), the effective limits.
func (s *Service) entitlementsOf(g *grantedEntitlements) Entitlements {
	if g == nil {
		return Entitlements{Plan: FreePlan, Features: []string{}, Limits: s.effectiveLimits(nil)}
	}
	known := ActiveFeatures()
	features := []string{}
	for _, name := range g.features {
		if !slices.Contains(features, name) && slices.ContainsFunc(known, func(f FeatureDef) bool { return f.Name == name }) {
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

// LimitsAndMetered is the effective limits of an organization and whether it has the spans_metered feature on (its
// spans have no hard cap), from one read (see limits.Source).
func (s *Service) LimitsAndMetered(ctx context.Context, tenantID string) (map[string]float64, bool, error) {
	ent, err := s.Entitlements(ctx, tenantID)
	return ent.Limits, ent.HasFeature(FeatureSpansMetered), err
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

// CheckLimit fails with LIMIT_EXCEEDED when one more would pass a count limit; current is the count that exists. A
// limit below the current use only stops new items. Rate limits (ingest, export) are 429.
func (e Entitlements) CheckLimit(name limits.Name, current int64) error {
	return limits.Effective(e.Limits).Check(name, current)
}
