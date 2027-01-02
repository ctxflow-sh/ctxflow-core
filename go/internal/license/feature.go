package license

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Feature is the name of a paid feature. Enterprise code names a feature with a constant of this type; the paid
// catalog (ActiveFeatures) is what decides which names exist.
type Feature string

// entitlementReader gives the entitlements of an organization; *Service implements it.
type entitlementReader interface {
	Entitlements(ctx context.Context, tenantID string) (Entitlements, error)
}

// Gate is what a paid route asks whether its feature is on. Only the core makes a working one, from the license
// service (Service.Gate); its fields are unexported, so enterprise code cannot build one that grants a feature. The zero
// Gate has no service and refuses every paid request (fail closed: 403 feature_not_licensed).
type Gate struct {
	src entitlementReader
	// appURL is the public URL of the app: where a refused sign-in may be sent back to.
	appURL string
}

// Gate is the gate of this service: the one the core hands to the enterprise code.
func (s *Service) Gate() Gate { return Gate{src: s, appURL: s.cfg.BaseURL} }

// TenantPrincipal is a guard principal that names the active organization: the one whose entitlements a paid route
// checks.
type TenantPrincipal interface {
	guard.SessionTenant | guard.Tenant
}

// tenantOf is the active organization of a principal; empty for none (the instance cert decides then).
func tenantOf[P TenantPrincipal](p P) string {
	switch v := any(p).(type) {
	case guard.SessionTenant:
		return v.TenantID
	case guard.Tenant:
		return v.TenantID
	}
	return ""
}

// requireFeature is nil when the feature is on for the organization. It fails closed: a read error is an error, never
// a pass.
func requireFeature(ctx context.Context, g Gate, feature Feature, tenantID string) error {
	notLicensed := apierr.Of(apierr.LicenseRequired, "", apierr.FeatureData{Code: "feature_not_licensed", Feature: string(feature)})
	if g.src == nil {
		return notLicensed
	}
	granted, err := g.src.Entitlements(ctx, tenantID)
	if err != nil {
		return err
	}
	if !granted.HasFeature(string(feature)) {
		return notLicensed
	}
	return nil
}

// mustBeActiveFeature panics at registration when this build does not know the feature.
func mustBeActiveFeature(feature Feature) {
	if !slices.ContainsFunc(ActiveFeatures(), func(f FeatureDef) bool { return f.Name == string(feature) }) {
		panic(fmt.Sprintf("license: paid route for feature %q, which this build does not know", feature))
	}
}

// FeatureRoute mounts a raw route (api.Raw) that answers only while feature is on for the organization of the
// request. The check runs on every request, after the guard and before h; when the feature is off the answer is
// LICENSE_REQUIRED (403) with data {code: "feature_not_licensed", feature}. Enterprise code registers paid routes only
// through this function (or FeatureOperation): the layers linter refuses a direct registration there. It panics at
// registration for a feature that is not in ActiveFeatures.
func FeatureRoute[P TenantPrincipal](a *api.API, g Gate, feature Feature, method, path string, gd guard.Guard[P],
	h func(w http.ResponseWriter, r *http.Request, principal P), opts ...api.RawOption,
) {
	mustBeActiveFeature(feature)
	api.Raw(a, method, path, gd, func(w http.ResponseWriter, r *http.Request, p P) {
		if err := requireFeature(r.Context(), g, feature, tenantOf(p)); err != nil {
			a.WriteError(w, err)
			return
		}
		h(w, r, p)
	}, opts...)
}

// FeatureOperation declares an operation (api.Register) that runs h only while feature is on for the organization of
// the request, with the same answer and rules as FeatureRoute. LICENSE_REQUIRED is added to the codes the operation
// declares. An operation exposed to MCP goes through the same check, because the tool call runs the registered
// operation.
func FeatureOperation[P TenantPrincipal, I, O any](a *api.API, g Gate, feature Feature, op api.Operation,
	gd guard.Guard[P], h func(ctx context.Context, principal P, in *I) (*O, error),
) {
	mustBeActiveFeature(feature)
	api.Register(a, withLicenseRequired(op), gd, func(ctx context.Context, p P, in *I) (*O, error) {
		if err := requireFeature(ctx, g, feature, tenantOf(p)); err != nil {
			return nil, err
		}
		return h(ctx, p, in)
	})
}

// withLicenseRequired is op with LICENSE_REQUIRED among the codes it declares.
func withLicenseRequired(op api.Operation) api.Operation {
	if !slices.Contains(op.Errors, apierr.LicenseRequired) {
		op.Errors = append(slices.Clone(op.Errors), apierr.LicenseRequired)
	}
	return op
}
