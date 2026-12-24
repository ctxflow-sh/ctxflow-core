// Package guard holds the access check of an API operation.
//
// A Guard is a value with unexported fields: the only ways to get one are the constructors of this
// package (None, Session, InstanceAdmin, Permission, ...), so an operation cannot be registered with a
// made-up guard. The guard decides who may call; the credential checks themselves (session, key,
// OAuth token) belong to the Authenticator the server is built with.
package guard

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Kind names the check a guard does. It is written to the OpenAPI document as x-guard.
type Kind string

// The kinds of guard.
const (
	KindNone          Kind = "none"
	KindSession       Kind = "session"
	KindInstanceAdmin Kind = "instance-admin"
	KindPermission    Kind = "permission"
	KindSessionTenant Kind = "session-tenant"
	KindBearer        Kind = "bearer"
)

// Permissions is a set of actions per resource, e.g. {"project": {"read"}}: what a role must allow.
type Permissions map[string][]string

// Call is what a guard knows about the request and the operation it protects.
type Call struct {
	// Request is the incoming request; the guard may read headers, cookies and the URL, not the body.
	Request *http.Request
	// Public is true when the operation is meant for the public API (audience public).
	Public bool
	// ProjectScope is true when the operation acts on one project (scope project).
	ProjectScope bool
	// ProjectID is the projectId of the request (path or query), empty when it has none.
	ProjectID string
}

// Guard checks a Call and yields the principal the handler receives.
type Guard[P any] struct {
	kind  Kind
	perms Permissions
	errs  []apierr.Code
	check func(a Authenticator, c Call) (P, error)
}

// Kind is the kind of check the guard does. The zero Guard has an empty kind.
func (g Guard[P]) Kind() Kind { return g.kind }

// Permissions is a copy of the permissions the guard requires; nil for any other kind.
func (g Guard[P]) Permissions() Permissions {
	if g.perms == nil {
		return nil
	}
	out := make(Permissions, len(g.perms))
	for resource, actions := range g.perms {
		out[resource] = slices.Clone(actions)
	}
	return out
}

// Errors are the codes the guard itself may raise. An operation declares them implicitly.
func (g Guard[P]) Errors() []apierr.Code { return slices.Clone(g.errs) }

// Valid is false for the zero Guard, which has no check.
func (g Guard[P]) Valid() bool { return g.check != nil }

// Check runs the guard. It returns an *apierr.Error for a refusal.
func (g Guard[P]) Check(a Authenticator, c Call) (P, error) {
	if g.check == nil {
		var zero P
		return zero, apierr.New(apierr.Internal, "guard is not valid")
	}
	return g.check(a, c)
}

// Anonymous is the principal of an operation with no guard.
type Anonymous struct{}

// None lets every request in. Use it for what is public by nature (health, sign-in methods).
func None() Guard[Anonymous] {
	return Guard[Anonymous]{
		kind:  KindNone,
		check: func(Authenticator, Call) (Anonymous, error) { return Anonymous{}, nil },
	}
}

// RefuseCredential is the refusal of a key or an access token where it is not accepted.
func RefuseCredential() error {
	return apierr.NewForbidden("This endpoint does not accept API keys or access tokens")
}

// sessionErrors are the codes of a guard that takes only a session: the check of a key or a token that was sent
// instead adds the refusals of that credential.
func sessionErrors(extra ...apierr.Code) []apierr.Code {
	return append([]apierr.Code{apierr.Unauthorized, apierr.Forbidden, apierr.RateLimited, apierr.Unavailable}, extra...)
}

// Session requires a signed-in user.
func Session() Guard[SessionUser] {
	return Guard[SessionUser]{
		kind:  KindSession,
		errs:  sessionErrors(),
		check: func(a Authenticator, c Call) (SessionUser, error) { return a.Session(c.Request) },
	}
}

// InstanceAdmin requires a signed-in instance administrator: 401 without a session, 403 for any
// other user. Every session guard answers 403 to a usable key or access token.
func InstanceAdmin() Guard[SessionUser] {
	return Guard[SessionUser]{
		kind:  KindInstanceAdmin,
		errs:  sessionErrors(),
		check: func(a Authenticator, c Call) (SessionUser, error) { return a.InstanceAdmin(c.Request) },
	}
}

// OptionalTenant requires a signed-in user and, when their session has an active organization, checks that they are
// still a member of it: 401 without a session, 403 for a non-member. A session with no active organization passes,
// with an empty TenantID.
func OptionalTenant() Guard[SessionTenant] {
	return Guard[SessionTenant]{
		kind:  KindSessionTenant,
		errs:  sessionErrors(apierr.NoActiveOrganization),
		check: func(a Authenticator, c Call) (SessionTenant, error) { return a.SessionTenant(c.Request) },
	}
}

// BrowserTenant is OptionalTenant for an operation of the web app alone: a service key or a personal token is told
// that the operation does not accept it (403), and not that it has no session. A key over its rate limit still
// gets 429.
func BrowserTenant() Guard[SessionTenant] {
	g := OptionalTenant()
	g.errs = []apierr.Code{apierr.Unauthorized, apierr.Forbidden, apierr.RateLimited}
	session := g.check
	g.check = func(a Authenticator, c Call) (SessionTenant, error) {
		tenant, err := session(a, c)
		if err == nil || c.Request.Header.Get("Authorization") == "" {
			return tenant, err
		}
		caller, callerErr := a.Caller(c.Request, Permissions{})
		if caller.Credential == CredentialKey {
			return SessionTenant{}, apierr.NewForbidden("This endpoint does not accept API keys")
		}
		var refused *apierr.Error
		if errors.As(callerErr, &refused) && refused.Code == apierr.RateLimited {
			return SessionTenant{}, callerErr
		}
		return SessionTenant{}, err
	}
	return g
}

// Can is Permission for the one action of one resource.
func Can(resource, action string) Guard[Tenant] {
	return Permission(Permissions{resource: {action}})
}

// Permission requires a caller whose role in the active organization holds want. The caller is a
// user (session) or, for public operations, a key or an OAuth token:
//   - a key only reaches an operation of the public audience (403 otherwise);
//   - a key limited to one project only reaches an operation of project scope (403 otherwise)
//     and gets a 404 for any other project in the request, as for a project that does not exist.
func Permission(want Permissions) Guard[Tenant] {
	return permission(want, func(c Caller) Tenant { return c.Tenant })
}

// PermissionCaller is Permission, with the same checks, for the operation that also needs to know which credential
// proved the caller.
func PermissionCaller(want Permissions) Guard[Caller] {
	return permission(want, func(c Caller) Caller { return c })
}

// permission is the check of Permission and PermissionCaller; principal picks what the handler receives.
func permission[P any](want Permissions, principal func(Caller) P) Guard[P] {
	wanted := make(Permissions, len(want))
	for resource, actions := range want {
		wanted[resource] = slices.Sorted(slices.Values(actions))
	}
	return Guard[P]{
		kind:  KindPermission,
		perms: wanted,
		errs: []apierr.Code{
			apierr.Unauthorized, apierr.NoActiveOrganization, apierr.Forbidden,
			apierr.RateLimited, apierr.Unavailable,
		},
		check: func(a Authenticator, c Call) (P, error) {
			var zero P
			caller, err := a.Caller(c.Request, wanted)
			if err != nil {
				return zero, refusalOf(caller, c, err)
			}
			if err := restrictKey(caller, c); err != nil {
				return zero, err
			}
			return principal(caller), nil
		},
	}
}

// refusalOf is the error for a caller refused with err. A key that the operation refuses whatever its role is told that, and
// not which role it lacks.
func refusalOf(caller Caller, c Call, err error) error {
	if caller.Credential == "" {
		return err // not known who calls
	}
	var de *apierr.Error
	if refused := restrictKey(caller, c); errors.As(refused, &de) && de.Code == apierr.Forbidden {
		return refused
	}
	return err
}

// restrictKey applies the rules for a credential that is not a session.
func restrictKey(caller Caller, c Call) error {
	if caller.Credential == CredentialSession {
		return nil
	}
	if !c.Public {
		return RefuseCredential()
	}
	limited := caller.Tenant.ProjectID
	if limited == "" {
		return nil
	}
	// Fail closed: a project-limited key reaches only operations that declare scope project.
	if !c.ProjectScope {
		return apierr.NewForbidden("This endpoint is not available to a key limited to one project")
	}
	if c.ProjectID != "" && c.ProjectID != limited {
		return apierr.NewNotFound("Project not found")
	}
	return nil
}

type mcpKey struct{}

// WithMCP marks ctx as the context of a request to the MCP endpoint, or of a tool call made on its behalf. An
// Authenticator uses IsMCP to accept a credential only where it was issued for (an OAuth access token names the MCP
// endpoint or the API, RFC 8707).
// Only the MCP endpoint and the in-process invoker of the contract layer call it.
func WithMCP(ctx context.Context) context.Context { return context.WithValue(ctx, mcpKey{}, true) }

// IsMCP reports whether ctx belongs to the MCP endpoint (see WithMCP).
func IsMCP(ctx context.Context) bool { v, _ := ctx.Value(mcpKey{}).(bool); return v }

// mcpRead is what the bearer guard asks of a role: every role of an organization reads projects.
var mcpRead = Permissions{"project": {"read"}}

// Bearer is the guard of a protocol endpoint that takes only `Authorization: Bearer` (MCP): clients of that protocol
// are not browsers, so the cookie is never read. It checks that the credential is valid (a key, or what the
// Authenticator accepts for IsMCP requests) and yields its caller; what the caller may do is checked per call, by the
// guard of each operation it invokes. A project-limited key passes here for the same reason.
func Bearer() Guard[Tenant] {
	return Guard[Tenant]{
		kind: KindBearer,
		errs: []apierr.Code{apierr.Unauthorized, apierr.Forbidden, apierr.RateLimited, apierr.Unavailable},
		check: func(a Authenticator, c Call) (Tenant, error) {
			r := c.Request.Clone(WithMCP(c.Request.Context()))
			r.Header.Del("Cookie")
			caller, err := a.Caller(r, mcpRead)
			if err != nil {
				return Tenant{}, err
			}
			return caller.Tenant, nil
		},
	}
}
