package license

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// Organization is the organization of a request that has no session, as core code resolved it (from a verified email
// domain, from a stored state). Enterprise code may only hand it on: it cannot build one (OrganizationOf and ID are
// outside what tools/layers lets it use), so the organization that is checked is the one the core acts on.
type Organization struct{ id string }

// OrganizationOf is the organization with that id. For core code only.
func OrganizationOf(id string) Organization { return Organization{id: id} }

// ID is the id of the organization; empty for none. For core code only.
func (o Organization) ID() string { return o.id }

// LogValue logs the organization as its id.
func (o Organization) LogValue() slog.Value { return slog.StringValue(o.id) }

// FeatureSignIn mounts the two routes of a sign-in that an organization runs: the operation op that starts it and the
// raw GET callbackPath that the browser comes back to. Neither has a session, so core code names the organization.
//
// No enterprise function gets the response writer before the license check. resolve and read name the organization and
// the subject of a start and of a callback (read with the context
// to check it in); start and finish run only while feature is on for that organization, and an empty one is refused (fail closed). The start answers LICENSE_REQUIRED (added to its codes) when it is off. A
// callback that read or the check refuses goes to refuse, which only names where to send the browser: the redirect,
// with the spent cookie, is written here (an empty address is a 500). It panics at registration for a feature that is
// not in ActiveFeatures.
func FeatureSignIn[S, T, I, O any](a *api.API, g Gate, feature Feature,
	op api.Operation,
	resolve func(ctx context.Context, in *I) (Organization, S, error),
	start func(ctx context.Context, org Organization, subject S) (*O, error),
	callbackPath, spentCookie string,
	read func(r *http.Request) (context.Context, Organization, T, error),
	finish func(w http.ResponseWriter, r *http.Request, org Organization, subject T),
	refuse func(r *http.Request, org Organization, subject T, err error) (location string),
) {
	mustBeActiveFeature(feature)
	api.Register(a, withLicenseRequired(op), guard.None(), func(ctx context.Context, _ guard.Anonymous, in *I) (*O, error) {
		org, subject, err := resolve(ctx, in)
		if err == nil {
			err = requireOrgFeature(ctx, g, feature, org)
		}
		if err != nil {
			return nil, err
		}
		return start(ctx, org, subject)
	})
	api.Raw(a, http.MethodGet, callbackPath, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) {
		ctx, org, subject, err := read(r)
		if err == nil {
			err = requireOrgFeature(ctx, g, feature, org)
		}
		if err == nil {
			finish(w, r, org, subject)
			return
		}
		location := refuse(r, org, subject, err)
		if location == "" {
			api.WriteError(w, api.ErrorBody{Status: http.StatusInternalServerError, Message: "Internal server error"})
			return
		}
		w.Header().Add("Set-Cookie", spentCookie)
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	})
}

// requireOrgFeature is requireFeature for the organization a route resolved: none is refused, never read as the
// instance.
func requireOrgFeature(ctx context.Context, g Gate, feature Feature, org Organization) error {
	if org.id == "" {
		g = Gate{}
	}
	return requireFeature(ctx, g, feature, org.id)
}
