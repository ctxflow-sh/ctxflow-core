package oauth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// TokenRequest is a request to the token or revoke endpoint: the form, and the client credentials of an
// Authorization: Basic header when it carried them.
type TokenRequest struct {
	Form                 url.Values
	BasicID, BasicSecret string
	HasBasic             bool
	// Verified is the client id a client assertion proved (set by Token and Revoke, never by the caller).
	Verified string
}

// credentials returns the client id, the secret and the method the client used to present them.
func (in TokenRequest) credentials() (id, secret, method string) {
	if in.Verified != "" {
		return in.Verified, "", "private_key_jwt"
	}
	if in.HasBasic {
		return in.BasicID, in.BasicSecret, "client_secret_basic"
	}
	if sec := in.Form.Get("client_secret"); sec != "" {
		return in.Form.Get("client_id"), sec, "client_secret_post"
	}
	return in.Form.Get("client_id"), "", ""
}

func (in TokenRequest) invalidClient(text string) *RefusalError {
	r := refuse("invalid_client", text)
	if in.HasBasic {
		r.Status, r.Challenge = 401, `Basic realm="oauth"`
	}
	return r
}

// authenticate checks the client of a token or revoke request.
func (s *Service) authenticate(ctx context.Context, in TokenRequest, grant string) (*GetClientRow, error) {
	id, secret, method := in.credentials()
	var row GetClientRow
	var missing bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		row, err = clientByIDTx(ctx, tx, id)
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	switch {
	case missing:
		return nil, in.invalidClient("client not found")
	case row.Disabled:
		return nil, in.invalidClient("client is disabled")
	}
	registered := "client_secret_basic"
	if row.TokenEndpointAuthMethod != nil {
		registered = *row.TokenEndpointAuthMethod
	}
	switch {
	case method != "" && registered != method:
		return nil, in.invalidClient("client registered for " + registered + " cannot use " + method)
	case registered == "private_key_jwt" && in.Verified == "":
		return nil, in.invalidClient("client registered for private_key_jwt must use client_assertion")
	case registered != "none" && registered != "private_key_jwt" && secret == "":
		return nil, in.invalidClient("client secret must be provided")
	case secret != "" && row.ClientSecret == nil:
		return nil, in.invalidClient("public client, client secret should not be received")
	case secret != "" && subtle.ConstantTimeCompare([]byte(secretbox.SHA256Base64(secret)), []byte(*row.ClientSecret)) != 1:
		return nil, in.invalidClient("invalid client_secret")
	}
	if grant != "" && !clientGrants(row.GrantTypes, grant) {
		return nil, refuse("unauthorized_client", "client is not authorized to use grant type "+grant)
	}
	return &row, nil
}

// withAssertion authenticates a request that carries a client assertion (RFC 7523) and records the client it proved.
// A request with none is returned as it is.
func (s *Service) withAssertion(ctx context.Context, in TokenRequest, endpoint string) (TokenRequest, error) {
	typ, assertion := in.Form.Get("client_assertion_type"), in.Form.Get("client_assertion")
	if typ == "" && assertion == "" {
		return in, nil
	}
	if typ == "" || assertion == "" {
		return in, refuse("invalid_client", "client_assertion and client_assertion_type must both be provided")
	}
	id, err := s.verifyAssertion(ctx, in, endpoint)
	if err != nil {
		return in, err
	}
	in.Verified = id
	return in, nil
}

// Token serves the token endpoint for the authorization code and refresh token grants.
func (s *Service) Token(ctx context.Context, in TokenRequest) (map[string]any, error) {
	in, err := s.withAssertion(ctx, in, s.id.Issuer+"/oauth2/token")
	if err != nil {
		return nil, err
	}
	switch g := in.Form.Get("grant_type"); g {
	case "authorization_code":
		return s.codeGrant(ctx, in)
	case "refresh_token":
		return s.refreshGrant(ctx, in)
	default:
		return nil, refuse("unsupported_grant_type", "unsupported grant_type "+g)
	}
}

func (s *Service) rejectCode(ctx context.Context, codeID string) error {
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return deleteTokensOfCodeTx(ctx, tx, codeID) }); err != nil {
		return err
	}
	return refuse("invalid_grant", "invalid code")
}

type storedCode struct {
	Query struct {
		ClientID      string `json:"client_id"`
		RedirectURI   string `json:"redirect_uri"`
		Scope         string `json:"scope"`
		CodeChallenge string `json:"code_challenge"`
		Method        string `json:"code_challenge_method"`
		Resource      any    `json:"resource"`
	} `json:"query"`
	UserID      string `json:"userId"`
	SessionID   string `json:"sessionId"`
	ReferenceID string `json:"referenceId"`
	AuthTime    int64  `json:"authTime"`
	Resource    any    `json:"resource"`
	// ConsentID is the consent the code was issued under.
	ConsentID string `json:"consentId"`
}

func resourceList(v any) []string {
	switch r := v.(type) {
	case string:
		return []string{r}
	case []any:
		var out []string
		for _, item := range r {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// codeFor reads the authorization code row; a missing or expired one revokes what the code issued.
func (s *Service) codeFor(ctx context.Context, codeID string) (storedCode, error) {
	var ver FindVerificationRow
	var missing bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		ver, err = verificationByIdentifierTx(ctx, tx, codeID)
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		return err
	}); err != nil {
		return storedCode{}, err
	}
	if missing || ver.ExpiresAt.Before(s.now()) {
		return storedCode{}, s.rejectCode(ctx, codeID)
	}
	var v storedCode
	if json.Unmarshal([]byte(ver.Value), &v) != nil {
		return storedCode{}, refuse("invalid_grant", "malformed verification value")
	}
	return v, nil
}

// checkBinding checks the code against the request: the client, the redirect address and the resources. It returns
// the resources of the grant.
func checkBinding(v storedCode, clientID, redirect string, requested []string) ([]string, error) {
	switch {
	case v.Query.ClientID != clientID:
		return nil, refuse("invalid_grant", "invalid client_id")
	case v.Query.RedirectURI != "" && redirect == "":
		return nil, refuse("invalid_request", "redirect_uri is required")
	case v.Query.RedirectURI != redirect:
		return nil, refuse("invalid_grant", "redirect_uri mismatch")
	}
	stored := resourceList(v.Resource)
	if stored == nil {
		stored = resourceList(v.Query.Resource)
	}
	if stored != nil && !scopesWithin(requested, stored) {
		return nil, refuse("invalid_target", "requested resource not authorized")
	}
	if len(requested) == 0 {
		return stored, nil
	}
	return requested, nil
}

// checkPKCE compares the code verifier with the challenge of the authorization request.
func checkPKCE(v storedCode, verifier string) error {
	switch {
	case v.Query.CodeChallenge != "" && verifier == "":
		return refuse("invalid_request", "code_verifier required because PKCE was used in authorization")
	case v.Query.CodeChallenge == "" && verifier != "":
		return refuse("invalid_request", "code_verifier provided but PKCE was not used in authorization")
	case v.Query.CodeChallenge == "":
		return nil
	}
	if v.Query.Method != "S256" || secretbox.SHA256Base64(verifier) != v.Query.CodeChallenge {
		return refuse("invalid_grant", "code verification failed")
	}
	return nil
}

// claimCode checks that the user and the session of the code are alive and consumes the code, once.
func (s *Service) claimCode(ctx context.Context, v storedCode, codeID string) error {
	var live, userOK bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		if userOK, err = userPresentTx(ctx, tx, v.UserID); err != nil || !userOK {
			return err
		}
		live, err = sessionActiveTx(ctx, tx, v.SessionID)
		return err
	}); err != nil {
		return err
	}
	switch {
	case !userOK:
		return refuse("invalid_user", "missing user, user may have been deleted")
	case !live:
		return refuse("invalid_request", "session no longer exists")
	}
	var claimed bool
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		claimed, err = claimVerificationTx(ctx, tx, codeID)
		return err
	}); err != nil {
		return err
	}
	if !claimed {
		return s.rejectCode(ctx, codeID)
	}
	return nil
}

func (s *Service) codeGrant(ctx context.Context, in TokenRequest) (map[string]any, error) {
	clientID, secret, _ := in.credentials()
	code, verifier := in.Form.Get("code"), in.Form.Get("code_verifier")
	switch {
	case clientID == "":
		return nil, refuse("invalid_request", "client_id is required")
	case code == "":
		return nil, refuse("invalid_request", "code is required")
	case secret == "" && verifier == "" && in.Verified == "":
		return nil, refuse("invalid_request", "Either code_verifier or client_secret is required")
	}
	client, err := s.authenticate(ctx, in, "authorization_code")
	if err != nil {
		return nil, err
	}
	codeID := secretbox.SHA256Base64(code)
	v, err := s.codeFor(ctx, codeID)
	if err != nil {
		return nil, err
	}
	requested := slices.DeleteFunc(slices.Clone(in.Form["resource"]), func(r string) bool { return r == "" })
	resources, err := checkBinding(v, clientID, in.Form.Get("redirect_uri"), requested)
	if err != nil {
		return nil, err
	}
	scopes := splitScopes(v.Query.Scope)
	if client.Scopes != nil && !scopesWithin(scopes, client.Scopes) {
		return nil, refuse("invalid_scope", "scope is not allowed for this client")
	}
	if err := checkPKCE(v, verifier); err != nil {
		return nil, err
	}
	if err := s.claimCode(ctx, v, codeID); err != nil {
		return nil, err
	}
	sid, ref := v.SessionID, v.ReferenceID
	return s.issue(ctx, issueParams{
		client: client, userID: v.UserID, scopes: scopes, resources: resources, sessionID: &sid, referenceID: &ref,
		codeID: &codeID, authTime: time.UnixMilli(v.AuthTime), consentID: v.ConsentID,
	})
}

type issueParams struct {
	client      *GetClientRow
	userID      string
	scopes      []string
	resources   []string
	sessionID   *string
	referenceID *string
	codeID      *string
	authTime    time.Time
	old         *FindRefreshRow
	// consentID is the consent the grant was made under; empty when it names none (then any live one of the same
	// user, client and organization).
	consentID string
}

var errNoConsent = refuse("invalid_grant", "the grant was revoked or never approved")

// requireGrantTx locks the consent behind a grant and returns its id. It is invalid_grant when that consent is gone or
// does not cover the access scope of the resources.
func (s *Service) requireGrantTx(ctx context.Context, tx db.Unscoped, p issueParams) (string, error) {
	var organization string
	if p.referenceID != nil {
		organization = *p.referenceID
	}
	consent, err := lockLiveConsentTx(ctx, tx, p.userID, p.client.ClientID, organization)
	if errors.Is(err, errGone) || (err == nil && !stands(consent, p.consentID, s.id.accessScope(p.resources))) {
		return "", errNoConsent
	}
	return consent.ID, err
}

// storeGrant requires the consent of the grant and, when refresh is set, stores a new refresh token and rotates the
// old row, all in one transaction: a revocation either comes first and nothing is stored, or waits and deletes what was
// stored. It returns the refresh token ("" without one) and the id of the consent.
func (s *Service) storeGrant(ctx context.Context, p issueParams, refresh bool, now time.Time) (raw, consentID string, err error) {
	id, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return "", "", err
	}
	if refresh {
		if raw, err = randx.String(32, randx.Letters); err != nil {
			return "", "", err
		}
	}
	authTime := p.authTime
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		if consentID, err = s.requireGrantTx(ctx, tx, p); err != nil || !refresh {
			return err
		}
		if p.old != nil {
			ok, err := rotateRefreshTx(ctx, tx, p.old.ID, now, now.Add(ReuseInterval))
			if err != nil {
				return err
			}
			if !ok {
				return refuse("invalid_grant", "invalid refresh token")
			}
		}
		return insertRefreshTx(ctx, tx, InsertRefreshParams{
			ID: id, Token: secretbox.SHA256Base64(raw), ClientID: p.client.ClientID, SessionID: p.sessionID,
			UserID: p.userID, ReferenceID: p.referenceID, AuthorizationCodeID: p.codeID, Resources: p.resources, Scopes: p.scopes,
			AuthTime: &authTime, Now: now, ExpiresAt: now.Add(RefreshTokenTTL),
		})
	})
	return raw, consentID, err
}

// accessClaims are the claims of an access token (RFC 9068), with the organization of the grant.
func (s *Service) accessClaims(p issueParams, iat, exp int64) (map[string]any, error) {
	jti, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return nil, err
	}
	claims := map[string]any{
		"sub": p.userID, "client_id": p.client.ClientID, "azp": p.client.ClientID, "scope": strings.Join(p.scopes, " "),
		"iss": s.id.Issuer, "iat": iat, "exp": exp, "jti": jti, "aud": p.resources[0], "consent_id": p.consentID,
	}
	if len(p.resources) > 1 {
		claims["aud"] = p.resources
	}
	if p.sessionID != nil && *p.sessionID != "" {
		claims["sid"] = *p.sessionID
	}
	if p.referenceID != nil && *p.referenceID != "" {
		claims["org"] = *p.referenceID
	}
	return claims, nil
}

// issue builds the access token (a JWT) and, for a client that may refresh and a grant with offline_access, the
// refresh token.
func (s *Service) issue(ctx context.Context, p issueParams) (map[string]any, error) {
	if len(p.resources) == 0 {
		return nil, refuse("invalid_target", "a resource is required")
	}
	now := s.now()
	iat := now.Unix()
	exp := iat + int64(AccessTokenTTL.Seconds())
	offline := slices.Contains(p.scopes, ScopeOffline) || (p.old != nil && slices.Contains(p.old.Scopes, ScopeOffline))
	refresh, consentID, err := s.storeGrant(ctx, p, offline && clientGrants(p.client.GrantTypes, "refresh_token"), now)
	if err != nil {
		return nil, err
	}
	p.consentID = consentID
	claims, err := s.accessClaims(p, iat, exp)
	if err != nil {
		return nil, err
	}
	token, err := s.signJWT(ctx, claims)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"access_token": token, "expires_in": exp - iat, "expires_at": exp, "token_type": "Bearer", "scope": strings.Join(p.scopes, " ")}
	if refresh != "" {
		body["refresh_token"] = refresh
		if p.old != nil {
			s.storeReplayResponse(ctx, p, body)
		}
	}
	return body, nil
}

type replayRequest struct {
	EffectiveScopes    []string `json:"effectiveScopes"`
	RequestedResources []string `json:"requestedResources,omitempty"`
}

func sorted(v []string) []string {
	out := slices.Clone(v)
	slices.Sort(out)
	return out
}

func (s *Service) storeReplayResponse(ctx context.Context, p issueParams, body map[string]any) {
	plain, err := json.Marshal(map[string]any{"request": replayRequest{sorted(p.scopes), sorted(p.resources)}, "response": body})
	if err == nil {
		var enc string
		if enc, err = Encrypt(s.secret, string(plain)); err == nil {
			err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return storeReplayTx(ctx, tx, p.old.ID, enc) })
		}
	}
	if err != nil {
		s.log.Error("oauth: refresh token rotation replay not stored", "error", err.Error())
	}
}

// replay returns the response stored when the token rotated, when the request is the same one.
func (s *Service) replay(old FindRefreshRow, scopes, resources []string) (map[string]any, bool) {
	if old.RotatedAt == nil || old.RotationReplayExpiresAt == nil || old.RotationReplayExpiresAt.Before(s.now()) || old.RotationReplayResponse == nil {
		return nil, false
	}
	plain, err := Decrypt(s.secret, *old.RotationReplayResponse)
	if err != nil {
		return nil, false
	}
	var stored struct {
		Request  replayRequest  `json:"request"`
		Response map[string]any `json:"response"`
	}
	if json.Unmarshal([]byte(plain), &stored) != nil {
		return nil, false
	}
	if !slices.Equal(sorted(stored.Request.EffectiveScopes), sorted(scopes)) || !slices.Equal(sorted(stored.Request.RequestedResources), sorted(resources)) {
		return nil, false
	}
	if exp, ok := stored.Response["expires_at"].(float64); ok {
		stored.Response["expires_in"] = max(0, int64(exp)-s.now().Unix())
	}
	return stored.Response, true
}

// loadRefresh reads the refresh token row and whether its session is alive; a missing row is invalid_grant.
func (s *Service) loadRefresh(ctx context.Context, token string) (FindRefreshRow, bool, error) {
	var old FindRefreshRow
	var missing, live bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		old, err = refreshByHashTx(ctx, tx, secretbox.SHA256Base64(token))
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		if err != nil || missing || old.SessionID == nil {
			return err
		}
		live, err = sessionActiveTx(ctx, tx, *old.SessionID)
		return err
	})
	if err == nil && missing {
		err = refuse("invalid_grant", "session not found")
	}
	return old, live, err
}

// refreshScopes returns the scopes of the new tokens: those asked for, which may not exceed the grant.
func refreshScopes(old FindRefreshRow, client *GetClientRow, asked string) ([]string, error) {
	scopes := old.Scopes
	if requested := splitScopes(asked); len(requested) > 0 {
		for _, sc := range requested {
			if !slices.Contains(old.Scopes, sc) {
				return nil, refuse("invalid_scope", "unable to issue scope "+sc)
			}
		}
		scopes = requested
	}
	if client.Scopes != nil && !scopesWithin(scopes, client.Scopes) {
		return nil, refuse("invalid_scope", "scope is not allowed for this client")
	}
	return scopes, nil
}

// reused answers a refresh token that was already revoked: inside the window a retry gets the stored response, while
// the consent of the grant stands; otherwise the grant is refused and, past the window, every refresh token of the client and user ends.
func (s *Service) reused(ctx context.Context, old FindRefreshRow, scopes, resources []string) (map[string]any, error) {
	if body, ok := s.replay(old, scopes, resources); ok {
		grant := issueParams{client: &GetClientRow{ClientID: old.ClientID}, userID: old.UserID, referenceID: old.ReferenceID, resources: resources}
		if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			_, err := s.requireGrantTx(ctx, tx, grant)
			return err
		}); err != nil {
			return nil, err
		}
		return body, nil
	}
	if old.RotationReplayExpiresAt == nil || old.RotationReplayExpiresAt.Before(s.now()) {
		if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			return deleteFamilyTx(ctx, tx, old.ClientID, old.UserID)
		}); err != nil {
			return nil, err
		}
	}
	return nil, refuse("invalid_grant", "invalid refresh token")
}

func (s *Service) refreshGrant(ctx context.Context, in TokenRequest) (map[string]any, error) {
	clientID, _, _ := in.credentials()
	token := in.Form.Get("refresh_token")
	switch {
	case clientID == "":
		return nil, refuse("invalid_request", "Missing required client_id")
	case token == "":
		return nil, refuse("invalid_request", "Missing a required refresh_token for refresh_token grant")
	}
	client, err := s.authenticate(ctx, in, "refresh_token")
	if err != nil {
		return nil, err
	}
	old, sessionLive, err := s.loadRefresh(ctx, token)
	if err != nil {
		return nil, err
	}
	if old.ClientID != clientID || old.ExpiresAt.Before(s.now()) {
		return nil, refuse("invalid_grant", "invalid refresh token")
	}
	resources := slices.DeleteFunc(slices.Clone(in.Form["resource"]), func(r string) bool { return r == "" })
	if len(resources) > 0 && old.Resources != nil && !scopesWithin(resources, old.Resources) {
		return nil, refuse("invalid_target", "requested resource invalid")
	}
	if len(resources) == 0 {
		resources = old.Resources
	}
	scopes, err := refreshScopes(old, client, in.Form.Get("scope"))
	if err != nil {
		return nil, err
	}
	// A grant without offline_access ends with its session.
	if !sessionLive && !slices.Contains(old.Scopes, ScopeOffline) && (old.SessionID != nil || old.AuthorizationCodeID != nil) {
		return nil, refuse("invalid_grant", "invalid refresh token")
	}
	if old.Revoked != nil {
		return s.reused(ctx, old, scopes, resources)
	}
	p := issueParams{
		client: client, userID: old.UserID, scopes: scopes, resources: resources, referenceID: old.ReferenceID,
		codeID: old.AuthorizationCodeID, authTime: old.CreatedAt, old: &old,
	}
	if sessionLive {
		p.sessionID = old.SessionID
	}
	if old.AuthTime != nil {
		p.authTime = *old.AuthTime
	}
	return s.issue(ctx, p)
}

// revokeRow revokes the refresh token row for the client. The refusal to answer is returned apart, so that the
// deletion of a family it may cause is committed.
func (s *Service) revokeRow(ctx context.Context, tx db.Unscoped, clientID, token string) (after error, err error) {
	row, err := refreshByHashTx(ctx, tx, secretbox.SHA256Base64(token))
	if errors.Is(err, errGone) {
		return refuse("invalid_request", "token not found"), nil
	}
	if err != nil {
		return nil, err
	}
	if row.Revoked != nil {
		if row.ClientID == clientID {
			err = deleteFamilyTx(ctx, tx, clientID, row.UserID)
		}
		return refuse("invalid_request", "refresh token revoked"), err
	}
	if row.ClientID != clientID {
		return nil, nil
	}
	ok, err := revokeRefreshTx(ctx, tx, row.ID, s.now())
	if err == nil && !ok {
		return refuse("invalid_request", "refresh token revoked"), nil
	}
	return nil, err
}

// Revoke serves the revocation endpoint (RFC 7009) for refresh tokens. A JWT access token cannot be revoked (it is
// checked against the consent on every request instead); an unknown token is invalid_request; a token that was
// already revoked ends the family of the client and user.
func (s *Service) Revoke(ctx context.Context, in TokenRequest) error {
	in, err := s.withAssertion(ctx, in, s.id.Issuer+"/oauth2/revoke")
	if err != nil {
		return err
	}
	if id, _, _ := in.credentials(); id == "" {
		return refuse("invalid_request", "Missing required client_id")
	}
	client, err := s.authenticate(ctx, in, "")
	if err != nil {
		return err
	}
	token := in.Form.Get("token")
	if token == "" {
		return refuse("invalid_request", "token is required")
	}
	if in.Form.Get("token_type_hint") != "refresh_token" && strings.Count(token, ".") == 2 {
		return refuse("unsupported_token_type", "JWT access tokens are self-contained and cannot be revoked server-side")
	}
	var after error
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		after, err = s.revokeRow(ctx, tx, client.ClientID, token)
		return err
	}); err != nil {
		return err
	}
	return after
}
