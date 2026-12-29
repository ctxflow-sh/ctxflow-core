package guard

import (
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// SessionUser is a signed-in user, as the session says.
type SessionUser struct {
	UserID string
	Email  string
	// EmailVerified is true when the user verified the email.
	EmailVerified bool
}

// SessionTenant is a signed-in user and the organization their session has active, if any.
type SessionTenant struct {
	User SessionUser
	// TenantID is the active organization, checked against the user's membership; empty when the session has none.
	TenantID string
	// Role is the role of the user in TenantID; empty when the session has no active organization.
	Role string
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
	// EmailVerified is true when the actor is a user who had verified the email when the request authenticated.
	EmailVerified bool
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
	// CredentialID identifies a credential that is not a session: the id of the key, or the client id of an OAuth
	// token; empty for a session. For a key, Tenant.Actor.Kind tells a service key (service) from a personal token
	// (user).
	CredentialID string
	// ExpiresAt is the expiry of an OAuth access token; zero for any other credential.
	ExpiresAt time.Time
}

// Authenticator verifies credentials. The server is built with one; the guards call it. Each
// method returns an *apierr.Error for a refusal (UNAUTHORIZED, FORBIDDEN, ...). The real
// implementation belongs with the auth module; the interface is defined here, by its consumer.
type Authenticator interface {
	// Session returns the signed-in user, or UNAUTHORIZED. The three session methods answer FORBIDDEN to a request
	// with no session and a usable key or access token (see RefuseCredential), and then also RATE_LIMITED or UNAVAILABLE.
	Session(r *http.Request) (SessionUser, error)
	// InstanceAdmin returns the signed-in user when they are an instance admin: UNAUTHORIZED
	// without a session, FORBIDDEN for any other user.
	InstanceAdmin(r *http.Request) (SessionUser, error)
	// SessionTenant returns the signed-in user and, when the session has an active organization, that organization
	// after the membership check: UNAUTHORIZED without a session, FORBIDDEN when the user is no longer a member. A
	// session with no active organization is not an error: TenantID is empty.
	SessionTenant(r *http.Request) (SessionTenant, error)
	// Caller returns who calls and in which organization when the role holds want: UNAUTHORIZED,
	// NO_ACTIVE_ORGANIZATION, FORBIDDEN, and for keys RATE_LIMITED or UNAVAILABLE.
	// A caller whose role lacks want is returned with the error; any other error comes with an empty Caller.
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

// SessionTenant refuses the request.
func (DenyAll) SessionTenant(*http.Request) (SessionTenant, error) {
	return SessionTenant{}, apierr.NewUnauthorized()
}

// Caller refuses the request.
func (DenyAll) Caller(*http.Request, Permissions) (Caller, error) {
	return Caller{}, apierr.NewUnauthorized()
}
