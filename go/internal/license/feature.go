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

// EntitlementReader gives the entitlements of an organization; *Service implements it.
type EntitlementReader interface {
	Entitlements(ctx context.Context, tenantID string) (Entitlements, error)
}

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
func requireFeature(ctx context.Context, ent EntitlementReader, feature, tenantID string) error {
	granted, err := ent.Entitlements(ctx, tenantID)
	if err != nil {
		return err
	}
	if !granted.HasFeature(feature) {
		return apierr.Of(apierr.LicenseRequired, "", apierr.FeatureData{Code: "feature_not_licensed", Feature: feature})
	}
	return nil
}

// mustBeActiveFeature panics at registration when this build does not know the feature.
func mustBeActiveFeature(feature string) {
	if !slices.ContainsFunc(ActiveFeatures(), func(f FeatureDef) bool { return f.Name == feature }) {
		panic(fmt.Sprintf("license: paid route for feature %q, which this build does not know", feature))
	}
}

// FeatureRoute mounts a raw route (api.Raw) that answers only while feature is on for the organization of the
// request. The check runs on every request, after the guard and before h; when the feature is off the answer is
// LICENSE_REQUIRED (403) with data {code: "feature_not_licensed", feature}. Enterprise code registers paid routes only
// through this function (or FeatureOperation): the layers linter refuses a direct registration there. It panics at
// registration for a feature that is not in ActiveFeatures.
func FeatureRoute[P TenantPrincipal](a *api.API, ent EntitlementReader, feature, method, path string, g guard.Guard[P],
	h func(w http.ResponseWriter, r *http.Request, principal P), opts ...api.RawOption,
) {
	mustBeActiveFeature(feature)
	api.Raw(a, method, path, g, func(w http.ResponseWriter, r *http.Request, p P) {
		if err := requireFeature(r.Context(), ent, feature, tenantOf(p)); err != nil {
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
func FeatureOperation[P TenantPrincipal, I, O any](a *api.API, ent EntitlementReader, feature string, op api.Operation,
	g guard.Guard[P], h func(ctx context.Context, principal P, in *I) (*O, error),
) {
	mustBeActiveFeature(feature)
	if !slices.Contains(op.Errors, apierr.LicenseRequired) {
		op.Errors = append(slices.Clone(op.Errors), apierr.LicenseRequired)
	}
	api.Register(a, op, g, func(ctx context.Context, p P, in *I) (*O, error) {
		if err := requireFeature(ctx, ent, feature, tenantOf(p)); err != nil {
			return nil, err
		}
		return h(ctx, p, in)
	})
}
