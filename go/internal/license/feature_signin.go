package license

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// OrganizationSubject is what a route without a session is about once it is resolved: something of one organization.
type OrganizationSubject interface {
	// Organization is the id of the organization.
	Organization() string
}

// FeatureSignIn mounts the two routes of a sign-in that an organization runs: the operation op that starts it and the
// raw GET callbackPath that the browser comes back to. Neither has a session, so the organization is not the one of a
// principal: the subject of each names it (from a verified email domain, from the stored state), and must take it from
// core code. resolve names the subject of a start; callback reads the request, answers what it refuses itself, and hands
// the subject to proceed. start and finish run only while feature is on for that organization, and an empty organization
// is refused (fail closed). The start answers LICENSE_REQUIRED (added to its codes) when it is off; the callback hands
// the refusal to refuse. It panics at registration for a feature that is not in ActiveFeatures.
func FeatureSignIn[S, T OrganizationSubject, I, O any](a *api.API, g Gate, feature Feature,
	op api.Operation,
	resolve func(ctx context.Context, in *I) (S, error),
	start func(ctx context.Context, subject S) (*O, error),
	callbackPath string,
	callback func(w http.ResponseWriter, r *http.Request, proceed func(ctx context.Context, subject T)),
	finish func(w http.ResponseWriter, r *http.Request, subject T),
	refuse func(w http.ResponseWriter, r *http.Request, subject T, err error),
) {
	mustBeActiveFeature(feature)
	api.Register(a, withLicenseRequired(op), guard.None(), func(ctx context.Context, _ guard.Anonymous, in *I) (*O, error) {
		subject, err := resolve(ctx, in)
		if err == nil {
			err = requireOrgFeature(ctx, g, feature, subject)
		}
		if err != nil {
			return nil, err
		}
		return start(ctx, subject)
	})
	api.Raw(a, http.MethodGet, callbackPath, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
		callback(w, r, func(ctx context.Context, subject T) {
			if err := requireOrgFeature(ctx, g, feature, subject); err != nil {
				refuse(w, r, subject, err)
				return
			}
			finish(w, r, subject)
		})
	})
}

// requireOrgFeature is requireFeature for the organization a route resolved: none is refused, never read as the
// instance.
func requireOrgFeature(ctx context.Context, g Gate, feature Feature, subject OrganizationSubject) error {
	tenantID := subject.Organization()
	if tenantID == "" {
		g = Gate{}
	}
	return requireFeature(ctx, g, feature, tenantID)
}
