package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// TokenRequest is a request to the token or revoke endpoint: the form, and the client credentials of an
// Authorization: Basic header when it carried them.
type TokenRequest struct {
	Form                 url.Values
	BasicID, BasicSecret string
	HasBasic             bool
}

// credentials returns the client id, the secret and the method the client used to present them.
func (in TokenRequest) credentials() (id, secret, method string) {
	if in.HasBasic {
		return in.BasicID, in.BasicSecret, "client_secret_basic"
	}
	if sec := in.Form.Get("client_secret"); sec != "" {
		return in.Form.Get("client_id"), sec, "client_secret_post"
	}
	return in.Form.Get("client_id"), "", ""
}

func (in TokenRequest) invalidClient(text string) *Refusal {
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
	case registered == "private_key_jwt":
		return nil, in.invalidClient("client registered for private_key_jwt must use client_assertion")
	case registered != "none" && secret == "":
		return nil, in.invalidClient("client secret must be provided")
	case secret != "" && row.ClientSecret == nil:
		return nil, in.invalidClient("public client, client secret should not be received")
	case secret != "" && subtle.ConstantTimeCompare([]byte(Hash(secret)), []byte(*row.ClientSecret)) != 1:
		return nil, in.invalidClient("invalid client_secret")
	}
	if grant != "" && !clientGrants(row.GrantTypes, grant) {
		return nil, refuse("unauthorized_client", "client is not authorized to use grant type "+grant)
	}
	return &row, nil
}

// Token serves the token endpoint for the authorization code and refresh token grants.
func (s *Service) Token(ctx context.Context, in TokenRequest) (map[string]any, error) {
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

func (s *Service) codeGrant(ctx context.Context, in TokenRequest) (map[string]any, error) {
	clientID, secret, _ := in.credentials()
	code, verifier, redirect := in.Form.Get("code"), in.Form.Get("code_verifier"), in.Form.Get("redirect_uri")
	if clientID == "" {
		return nil, refuse("invalid_request", "client_id is required")
	}
	if code == "" {
		return nil, refuse("invalid_request", "code is required")
	}
	if secret == "" && verifier == "" {
		return nil, refuse("invalid_request", "Either code_verifier or client_secret is required")
	}
	client, err := s.authenticate(ctx, in, "authorization_code")
	if err != nil {
		return nil, err
	}
	codeID := Hash(code)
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
		return nil, err
	}
	if missing || ver.ExpiresAt.Before(s.now()) {
		return nil, s.rejectCode(ctx, codeID)
	}
	var v storedCode
	if json.Unmarshal([]byte(ver.Value), &v) != nil {
		return nil, refuse("invalid_grant", "malformed verification value")
	}
	if v.Query.ClientID != clientID {
		return nil, refuse("invalid_grant", "invalid client_id")
	}
	switch {
	case v.Query.RedirectURI != "" && redirect == "":
		return nil, refuse("invalid_request", "redirect_uri is required")
	case v.Query.RedirectURI != redirect:
		return nil, refuse("invalid_grant", "redirect_uri mismatch")
	}
	stored := resourceList(v.Resource)
	if stored == nil {
		stored = resourceList(v.Query.Resource)
	}
	requested := slices.DeleteFunc(slices.Clone(in.Form["resource"]), func(r string) bool { return r == "" })
	if stored != nil && !scopesWithin(requested, stored) {
		return nil, refuse("invalid_target", "requested resource not authorized")
	}
	resources := requested
	if len(resources) == 0 {
		resources = stored
	}
	scopes := splitScopes(v.Query.Scope)
	if client.Scopes != nil && !scopesWithin(scopes, client.Scopes) {
		return nil, refuse("invalid_scope", "scope is not allowed for this client")
	}
	switch {
	case v.Query.CodeChallenge != "" && verifier == "":
		return nil, refuse("invalid_request", "code_verifier required because PKCE was used in authorization")
	case v.Query.CodeChallenge == "" && verifier != "":
		return nil, refuse("invalid_request", "code_verifier provided but PKCE was not used in authorization")
	case v.Query.CodeChallenge != "":
		sum := sha256.Sum256([]byte(verifier))
		if v.Query.Method != "S256" || base64.RawURLEncoding.EncodeToString(sum[:]) != v.Query.CodeChallenge {
			return nil, refuse("invalid_grant", "code verification failed")
		}
	}
	var live, userOK bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		if userOK, err = userPresentTx(ctx, tx, v.UserID); err != nil || !userOK {
			return err
		}
		live, err = sessionActiveTx(ctx, tx, v.SessionID)
		return err
	}); err != nil {
		return nil, err
	}
	if !userOK {
		return nil, refuse("invalid_user", "missing user, user may have been deleted")
	}
	if !live {
		return nil, refuse("invalid_request", "session no longer exists")
	}
	var claimed bool
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		claimed, err = claimVerificationTx(ctx, tx, codeID)
		return err
	}); err != nil {
		return nil, err
	}
	if !claimed {
		return nil, s.rejectCode(ctx, codeID)
	}
	sid, ref := v.SessionID, v.ReferenceID
	return s.issue(ctx, issueParams{client: client, userID: v.UserID, scopes: scopes, resources: resources, sessionID: &sid, referenceID: &ref,
		codeID: &codeID, authTime: time.UnixMilli(v.AuthTime)})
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
}

// issue builds the access token (a JWT) and, for a client that may refresh and a grant with offline_access, the
// refresh token; on a refresh it rotates the old row in the same transaction.
func (s *Service) issue(ctx context.Context, p issueParams) (map[string]any, error) {
	if len(p.resources) == 0 {
		return nil, refuse("invalid_target", "a resource is required")
	}
	for _, r := range p.resources {
		if r != s.id.MCPResource {
			return nil, refuse("invalid_target", "requested resource "+r+" is not configured")
		}
	}
	now := s.now()
	iat := now.Unix()
	exp := iat + int64(AccessTokenTTL.Seconds())
	offline := slices.Contains(p.scopes, ScopeOffline) || (p.old != nil && slices.Contains(p.old.Scopes, ScopeOffline))
	var refresh string
	if offline && clientGrants(p.client.GrantTypes, "refresh_token") {
		raw, err := Random(32, Letters)
		if err != nil {
			return nil, err
		}
		id, err := Random(32, Alphanumeric)
		if err != nil {
			return nil, err
		}
		authTime := p.authTime
		err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			if p.old != nil {
				ok, err := rotateRefreshTx(ctx, tx, p.old.ID, now, now.Add(ReuseInterval))
				if err != nil {
					return err
				}
				if !ok {
					return refuse("invalid_grant", "invalid refresh token")
				}
			}
			return insertRefreshTx(ctx, tx, InsertRefreshParams{ID: id, Token: Hash(raw), ClientID: p.client.ClientID, SessionID: p.sessionID,
				UserID: p.userID, ReferenceID: p.referenceID, AuthorizationCodeID: p.codeID, Resources: p.resources, Scopes: p.scopes,
				AuthTime: &authTime, Now: now, ExpiresAt: now.Add(RefreshTokenTTL)})
		})
		if err != nil {
			return nil, err
		}
		refresh = raw
	}
	jti, err := Random(32, Alphanumeric)
	if err != nil {
		return nil, err
	}
	claims := map[string]any{"sub": p.userID, "client_id": p.client.ClientID, "azp": p.client.ClientID, "scope": strings.Join(p.scopes, " "),
		"iss": s.id.Issuer, "iat": iat, "exp": exp, "jti": jti}
	if len(p.resources) == 1 {
		claims["aud"] = p.resources[0]
	} else {
		claims["aud"] = p.resources
	}
	if p.sessionID != nil && *p.sessionID != "" {
		claims["sid"] = *p.sessionID
	}
	if p.referenceID != nil && *p.referenceID != "" {
		claims["org"] = *p.referenceID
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

func (s *Service) refreshGrant(ctx context.Context, in TokenRequest) (map[string]any, error) {
	clientID, _, _ := in.credentials()
	token := in.Form.Get("refresh_token")
	if clientID == "" {
		return nil, refuse("invalid_request", "Missing required client_id")
	}
	if token == "" {
		return nil, refuse("invalid_request", "Missing a required refresh_token for refresh_token grant")
	}
	client, err := s.authenticate(ctx, in, "refresh_token")
	if err != nil {
		return nil, err
	}
	var old FindRefreshRow
	var missing, sessionLive bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		old, err = refreshByHashTx(ctx, tx, Hash(token))
		if errors.Is(err, errGone) {
			missing, err = true, nil
		}
		if err != nil || missing || old.SessionID == nil {
			return err
		}
		sessionLive, err = sessionActiveTx(ctx, tx, *old.SessionID)
		return err
	}); err != nil {
		return nil, err
	}
	switch {
	case missing:
		return nil, refuse("invalid_grant", "session not found")
	case old.ClientID != clientID, old.ExpiresAt.Before(s.now()):
		return nil, refuse("invalid_grant", "invalid refresh token")
	}
	requestedResources := slices.DeleteFunc(slices.Clone(in.Form["resource"]), func(r string) bool { return r == "" })
	if len(requestedResources) > 0 && old.Resources != nil && !scopesWithin(requestedResources, old.Resources) {
		return nil, refuse("invalid_target", "requested resource invalid")
	}
	scopes := old.Scopes
	if requested := splitScopes(in.Form.Get("scope")); len(requested) > 0 {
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
	resources := requestedResources
	if len(resources) == 0 {
		resources = old.Resources
	}
	// A grant without offline_access ends with its session.
	if !sessionLive && !slices.Contains(old.Scopes, ScopeOffline) && (old.SessionID != nil || old.AuthorizationCodeID != nil) {
		return nil, refuse("invalid_grant", "invalid refresh token")
	}
	if old.Revoked != nil {
		if body, ok := s.replay(old, scopes, resources); ok {
			return body, nil
		}
		if old.RotationReplayExpiresAt == nil || old.RotationReplayExpiresAt.Before(s.now()) {
			if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return deleteFamilyTx(ctx, tx, clientID, old.UserID) }); err != nil {
				return nil, err
			}
		}
		return nil, refuse("invalid_grant", "invalid refresh token")
	}
	var sid *string
	if sessionLive {
		sid = old.SessionID
	}
	authTime := old.CreatedAt
	if old.AuthTime != nil {
		authTime = *old.AuthTime
	}
	return s.issue(ctx, issueParams{client: client, userID: old.UserID, scopes: scopes, resources: resources, sessionID: sid,
		referenceID: old.ReferenceID, codeID: old.AuthorizationCodeID, authTime: authTime, old: &old})
}

// Revoke serves the revocation endpoint (RFC 7009) for refresh tokens. A JWT access token cannot be revoked (it is
// checked against the consent on every request instead); an unknown token is invalid_request; a token that was
// already revoked ends the family of the client and user.
func (s *Service) Revoke(ctx context.Context, in TokenRequest) error {
	clientID, _, _ := in.credentials()
	if clientID == "" {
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
	if hint := in.Form.Get("token_type_hint"); hint != "refresh_token" && strings.Count(token, ".") == 2 {
		return refuse("unsupported_token_type", "JWT access tokens are self-contained and cannot be revoked server-side")
	}
	var after error // the refusal to answer once the family deletion is committed
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		row, err := refreshByHashTx(ctx, tx, Hash(token))
		if errors.Is(err, errGone) {
			return refuse("invalid_request", "token not found")
		}
		if err != nil {
			return err
		}
		if row.Revoked != nil {
			if row.ClientID == client.ClientID {
				if err := deleteFamilyTx(ctx, tx, client.ClientID, row.UserID); err != nil {
					return err
				}
			}
			after = refuse("invalid_request", "refresh token revoked")
			return nil
		}
		if row.ClientID != client.ClientID {
			return nil
		}
		ok, err := revokeRefreshTx(ctx, tx, row.ID, s.now())
		if err != nil {
			return err
		}
		if !ok {
			after = refuse("invalid_request", "refresh token revoked")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return after
}
