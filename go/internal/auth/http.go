package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Config is what the credential checks are built with.
type Config struct {
	// Secret signs the session cookie (CTXFLOW_AUTH_SECRET).
	Secret string
	// BaseURL is the public URL of the app (CTXFLOW_BASE_URL): it picks the cookie names and is the
	// origin a mutating request must come from.
	BaseURL string
	// TrustedIPHeader names the header that carries the client address (CTXFLOW_TRUSTED_IP_HEADER).
	TrustedIPHeader string
	// InstanceAdmins are the emails of the instance administrators (CTXFLOW_INSTANCE_ADMINS).
	InstanceAdmins string
	// OAuthOff is true when the OAuth server is off (CTXFLOW_OAUTH=off): a JWT-shaped bearer is then no access token.
	OAuthOff bool
}

// Authenticator implements guard.Authenticator on the account tables. Build it with
// NewAuthenticator and wrap the server with Middleware, which lets it set response headers (the
// renewed session cookie, Retry-After). The WWW-Authenticate of a 401 is written by the contract layer.
type Authenticator struct {
	svc    *Service
	secret string
	cookie CookieNames
	admins map[string]bool
	// oauthOff: a JWT-shaped bearer is not an access token (see Config.OAuthOff).
	oauthOff bool
	// bearer resolves an OAuth access token; set with SetBearerResolver.
	bearer func(ctx context.Context, token string, onMCP bool) (Principal, error)
	// activity is called when a session or a credential resolved: the request has reached the database. It starts the
	// background jobs that are due and must return at once; set with SetActivity.
	activity func()
}

var _ guard.Authenticator = (*Authenticator)(nil)

// NewAuthenticator returns the Authenticator for cfg that checks through svc.
func NewAuthenticator(svc *Service, cfg Config) *Authenticator {
	return &Authenticator{svc: svc, secret: cfg.Secret, cookie: CookieNamesFor(cfg.BaseURL), admins: InstanceAdmins(cfg.InstanceAdmins), oauthOff: cfg.OAuthOff}
}

// SetBearerResolver plugs in the check of an OAuth access token (the oauth module, which imports this package). The
// Authenticator tells it whether the request is marked with guard.IsMCP: a token is valid on the MCP endpoint or on
// the API, never on both.
func (a *Authenticator) SetBearerResolver(resolve func(ctx context.Context, token string, onMCP bool) (Principal, error)) {
	a.bearer = resolve
}

// SetActivity sets what runs when a request authenticates with a session or a credential that resolves (the jobclaim
// trigger). It must return at once.
func (a *Authenticator) SetActivity(fn func()) { a.activity = fn }

// active reports activity to the hook, when there is one.
func (a *Authenticator) active() {
	if a.activity != nil {
		a.activity()
	}
}

// Session returns the signed-in user: UNAUTHORIZED without a session, FORBIDDEN for a usable key or access token.
func (a *Authenticator) Session(r *http.Request) (guard.SessionUser, error) {
	sess, err := a.sessionOnly(r)
	if err != nil {
		return guard.SessionUser{}, err
	}
	return guard.SessionUser{UserID: sess.UserID, Email: sess.Email, EmailVerified: sess.EmailVerified}, nil
}

// SessionInfo is the session of a request as the OAuth server reads it.
type SessionInfo struct {
	ID                   string
	UserID               string
	ActiveOrganizationID string
	CreatedAt            time.Time
	EmailVerified        bool
}

// SessionInfo returns the session of the cookie of the request, or UNAUTHORIZED.
func (a *Authenticator) SessionInfo(r *http.Request) (SessionInfo, error) {
	sess, err := a.session(r)
	if err != nil {
		return SessionInfo{}, err
	}
	return SessionInfo{ID: sess.ID, UserID: sess.UserID, ActiveOrganizationID: sess.ActiveOrganizationID, CreatedAt: sess.CreatedAt, EmailVerified: sess.EmailVerified}, nil
}

// InstanceAdmin returns the signed-in user when their verified email is listed in
// CTXFLOW_INSTANCE_ADMINS: UNAUTHORIZED without a session, FORBIDDEN for any other user and for a usable key or
// access token. With the list empty nobody is an administrator.
func (a *Authenticator) InstanceAdmin(r *http.Request) (guard.SessionUser, error) {
	sess, err := a.sessionOnly(r)
	if err != nil {
		return guard.SessionUser{}, err
	}
	if !IsInstanceAdmin(a.admins, sess.Email, sess.EmailVerified) {
		return guard.SessionUser{}, apierr.NewForbidden("")
	}
	return guard.SessionUser{UserID: sess.UserID, Email: sess.Email, EmailVerified: sess.EmailVerified}, nil
}

// SessionTenant returns the signed-in user and the active organization of the session, checked against the
// membership of the user. A session with no active organization gives an empty TenantID.
func (a *Authenticator) SessionTenant(r *http.Request) (guard.SessionTenant, error) {
	sess, err := a.sessionOnly(r)
	if err != nil {
		return guard.SessionTenant{}, err
	}
	user := guard.SessionUser{UserID: sess.UserID, Email: sess.Email, EmailVerified: sess.EmailVerified}
	if sess.ActiveOrganizationID == "" {
		return guard.SessionTenant{User: user}, nil
	}
	p, err := a.svc.SessionPrincipal(r.Context(), sess)
	if err != nil {
		return guard.SessionTenant{}, err
	}
	return guard.SessionTenant{User: user, TenantID: p.TenantID, Role: string(p.Role)}, nil
}

// roleRefusal says which role a key or a token lacks. A session gets no text: the web app has its own for it.
func roleRefusal(cred guard.Credential, have Role, want Permissions) string {
	needed, ok := lowestRole(want)
	if cred == guard.CredentialSession || !ok {
		return ""
	}
	return "This action needs the " + string(needed) + " role; this credential has the " + string(have) + " role"
}

// Caller returns who calls and in which organization when the role holds want. A request with
// `Authorization: Bearer` and a key or an access token is checked as that, on every request; anything else
// takes the cookie path. A bearer key and a cookie together: the key wins. A caller whose role lacks want is returned
// with the error; any other error comes with an empty Caller.
func (a *Authenticator) Caller(r *http.Request, want guard.Permissions) (guard.Caller, error) {
	p, cred, err := a.bearerPrincipal(r)
	if cred == "" {
		cred = guard.CredentialSession
		var sess Session
		if sess, err = a.session(r); err == nil {
			p, err = a.svc.SessionPrincipal(r.Context(), sess)
		}
	}
	if err != nil {
		return guard.Caller{}, err
	}
	if cred != guard.CredentialSession { // a session reported its activity when it opened
		a.active()
	}
	caller := guard.Caller{Credential: cred, CredentialID: p.CredentialID, Tenant: guard.Tenant{
		Actor:     guard.Actor{Kind: guard.ActorKind(p.Actor), ID: p.ActorID},
		TenantID:  p.TenantID,
		Role:      string(p.Role),
		ProjectID: p.ProjectID, EmailVerified: p.EmailVerified,
	}, ExpiresAt: p.ExpiresAt}
	if !p.Role.Allows(Permissions(want)) {
		return caller, apierr.NewForbidden(roleRefusal(cred, p.Role, Permissions(want)))
	}
	return caller, nil
}

// sessionOnly is the session of a request that only a session may make. The bearer is read only when there is no
// session: a key or an access token that is usable is then FORBIDDEN, and not UNAUTHORIZED.
func (a *Authenticator) sessionOnly(r *http.Request) (Session, error) {
	sess, err := a.session(r)
	if de, ok := errors.AsType[*apierr.Error](err); !ok || de.Code != apierr.Unauthorized {
		return sess, err
	}
	_, cred, refused := a.bearerPrincipal(r)
	switch {
	case cred == "":
		return Session{}, err
	case refused != nil:
		return Session{}, refused
	}
	a.active()
	return Session{}, guard.RefuseCredential()
}

// bearerPrincipal checks the key or the OAuth access token of the Authorization header; the credential is empty when
// the request presents neither.
func (a *Authenticator) bearerPrincipal(r *http.Request) (Principal, guard.Credential, error) {
	var p Principal
	var cred guard.Credential
	var err error
	kind, secret, isKey := presentedKey(r)
	switch {
	case isKey:
		cred = guard.CredentialKey
		p, err = a.svc.KeyPrincipal(r.Context(), kind, secret)
	case !a.oauthOff && presentedToken(r):
		cred = guard.CredentialOAuth
		p, err = a.tokenPrincipal(r)
	}
	if rl, ok := errors.AsType[*RateLimitError](err); ok {
		setHeader(r.Context(), "Retry-After", strconv.Itoa(rl.RetryAfter))
	}
	return p, cred, err
}

// tokenPrincipal resolves the OAuth access token of a request for its surface (RFC 8707).
func (a *Authenticator) tokenPrincipal(r *http.Request) (Principal, error) {
	if a.bearer == nil {
		return Principal{}, apierr.NewUnauthorized()
	}
	secret, _ := BearerSecret(r.Header.Get("Authorization"))
	return a.bearer(r.Context(), secret, guard.IsMCP(r.Context()))
}

// presentedKey is the key of `Authorization: Bearer <secret>`, when the secret has the prefix of one.
func presentedKey(r *http.Request) (KeyKind, string, bool) {
	secret, ok := BearerSecret(r.Header.Get("Authorization"))
	if !ok {
		return "", "", false
	}
	kind, ok := KindOfSecret(secret)
	return kind, secret, ok
}

// presentedToken is true for a bearer secret shaped like a JWT: an OAuth access token, not a key.
func presentedToken(r *http.Request) bool {
	secret, ok := BearerSecret(r.Header.Get("Authorization"))
	return ok && LooksLikeJWT(secret)
}

// OpenSession returns the session of the request cookie, for the routes of another module that act on it:
// UNAUTHORIZED when there is none.
func (a *Authenticator) OpenSession(r *http.Request) (Session, error) { return a.session(r) }

// session reads the session of the cookie: its signature, then the row. A session due for renewal
// is renewed and the cookie is written again, unless the user did not ask to be remembered.
func (a *Authenticator) session(r *http.Request) (Session, error) {
	c, err := r.Cookie(a.cookie.Session)
	if err != nil {
		return Session{}, apierr.NewUnauthorized()
	}
	token, ok := verifyCookie(a.secret, c.Value)
	if !ok {
		return Session{}, apierr.NewUnauthorized()
	}
	renew := !a.dontRemember(r)
	sess, err := a.svc.OpenSession(r.Context(), token, renew)
	if err != nil {
		return Session{}, err
	}
	if sess.Renewed {
		a.setSessionCookie(r.Context(), token)
	}
	a.active()
	return sess, nil
}

// dontRemember is true when the user signed in without "remember me": the session is not renewed.
func (a *Authenticator) dontRemember(r *http.Request) bool {
	c, err := r.Cookie(a.cookie.DontRemember)
	if err != nil {
		return false
	}
	_, ok := verifyCookie(a.secret, c.Value)
	return ok
}

// setSessionCookie writes the session cookie again with a new lifetime, on renewal.
func (a *Authenticator) setSessionCookie(ctx context.Context, token string) {
	line := fmt.Sprintf("%s=%s; Max-Age=%d; Path=/; HttpOnly; SameSite=Lax",
		a.cookie.Session, url.QueryEscape(SignValue(a.secret, token)), int(SessionLifetime.Seconds()))
	if a.cookie.Secure {
		line += "; Secure"
	}
	addHeader(ctx, "Set-Cookie", line)
}

// verifyCookie returns the value of a signed cookie as it came on the wire (URL-encoded).
func verifyCookie(secret, raw string) (string, bool) {
	text, err := url.PathUnescape(raw)
	if err != nil {
		text = raw
	}
	return VerifyValue(secret, text)
}
