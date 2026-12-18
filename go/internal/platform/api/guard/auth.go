package guard

import (
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// SessionUser is a signed-in user, as the session says.
type SessionUser struct {
	UserID string
	Email  string
}

// ActorKind tells who acts: a person or a service key.
type ActorKind string

// The kinds of actor.
const (
	ActorUser    ActorKind = "user"
	ActorService ActorKind = "service"
)

// Actor is who acts. A service key has no user, so a use case that needs one decides what to do.
type Actor struct {
	Kind ActorKind
	// ID is the user id for a user and the key id for a service.
	ID string
}

// Tenant is who calls and in which organization: what a service takes instead of a request.
type Tenant struct {
	Actor Actor
	// TenantID is the active organization, never read from the client.
	TenantID string
	// Role is the role of the actor in TenantID.
	Role string
	// ProjectID is set for a key limited to one project: the only project the caller may touch.
	ProjectID string
}

// Credential is how a request proved who it is.
type Credential string

// The credentials.
const (
	CredentialSession Credential = "session"
	CredentialKey     Credential = "key"   // service key or personal token
	CredentialOAuth   Credential = "oauth" // OAuth access token
)

// Caller is a Tenant and the credential that proved it.
type Caller struct {
	Tenant     Tenant
	Credential Credential
}

// Authenticator verifies credentials. The server is built with one; the guards call it. Each
// method returns an *apierr.Error for a refusal (UNAUTHORIZED, FORBIDDEN, ...). The real
// implementation belongs with the auth module; the interface is defined here, by its consumer.
type Authenticator interface {
	// Session returns the signed-in user, or UNAUTHORIZED.
	Session(r *http.Request) (SessionUser, error)
	// InstanceAdmin returns the signed-in user when they are an instance admin: UNAUTHORIZED
	// without a session, FORBIDDEN for any other user.
	InstanceAdmin(r *http.Request) (SessionUser, error)
	// Caller returns who calls and in which organization when the role holds want: UNAUTHORIZED,
	// NO_ACTIVE_ORGANIZATION, FORBIDDEN, and for keys RATE_LIMITED or UNAVAILABLE.
	Caller(r *http.Request, want Permissions) (Caller, error)
}

// DenyAll is the Authenticator of a server that has no credential check yet: it refuses every
// request that needs a credential, so nothing is open by mistake.
type DenyAll struct{}

// Session refuses the request.
func (DenyAll) Session(*http.Request) (SessionUser, error) {
	return SessionUser{}, apierr.NewUnauthorized()
}

// InstanceAdmin refuses the request.
func (DenyAll) InstanceAdmin(*http.Request) (SessionUser, error) {
	return SessionUser{}, apierr.NewUnauthorized()
}

// Caller refuses the request.
func (DenyAll) Caller(*http.Request, Permissions) (Caller, error) {
	return Caller{}, apierr.NewUnauthorized()
}
