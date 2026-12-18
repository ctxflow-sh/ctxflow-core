package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// AuthorizeRequest is an authorization request: its parameters, the session it came with (nil for none) and where
// the flow stands.
type AuthorizeRequest struct {
	Params  url.Values
	Session *Session
	// PostDone is true when the organization step is done for this session (the signed query says so).
	PostDone bool
	// Continuation is true when the request comes from the organization step itself.
	Continuation bool
}

func (s *Service) errorPage(code, description string) string {
	return s.id.Base() + "/api/auth/error?" + url.Values{"error": {code}, "error_description": {description}}.Encode()
}

// clientError redirects to the client with an authorization error (RFC 6749 4.1.2.1, RFC 9207 iss).
func (s *Service) clientError(redirect, state, code, description string) string {
	u, err := url.Parse(redirect)
	if err != nil {
		return s.errorPage(code, description)
	}
	q := u.Query()
	q.Set("error", code)
	q.Set("error_description", description)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", s.id.Issuer)
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Service) page(path string, params url.Values, postDoneFor string) string {
	return s.id.Base() + path + "?" + SignQuery(s.secret, params, postDoneFor, s.now())
}

func scopesWithin(have, allowed []string) bool {
	for _, sc := range have {
		if !slices.Contains(allowed, sc) {
			return false
		}
	}
	return true
}

// authRequest is an authorization request after its parameters were checked.
type authRequest struct {
	q         url.Values
	clientID  string
	scopes    []string
	resources []string
}

// Authorize runs the authorization request and returns where to send the browser: the client with a code or an
// error, the login page, the consent page, or the error page. A *Refusal is an answer with no redirect.
func (s *Service) Authorize(ctx context.Context, in AuthorizeRequest) (string, error) {
	q := cloneValues(in.Params)
	client, early, err := s.requestClient(ctx, q)
	if err != nil || early != "" {
		return early, err
	}
	req, early, err := s.requestParams(ctx, q, client)
	if err != nil || early != "" {
		return early, err
	}
	return s.afterChecks(ctx, in, req)
}

// requestClient checks the client and the redirect address of a request; a non-empty address is the answer.
func (s *Service) requestClient(ctx context.Context, q url.Values) (*GetClientRow, string, error) {
	switch rt := q.Get("response_type"); {
	case rt == "":
		return nil, s.errorPage("invalid_request", "response_type is required"), nil
	case rt != "code":
		return nil, s.errorPage("unsupported_response_type", "unsupported response type"), nil
	case q.Get("client_id") == "":
		return nil, s.errorPage("invalid_request", "client_id is required"), nil
	}
	client, err := s.clientFor(ctx, q.Get("client_id"))
	if err != nil {
		return nil, "", err
	}
	switch {
	case client == nil:
		return nil, s.errorPage("invalid_client", "client not found"), nil
	case client.Disabled:
		return nil, s.errorPage("client_disabled", "client is disabled"), nil
	case !clientGrants(client.GrantTypes, "authorization_code"):
		return nil, s.errorPage("unauthorized_client", "client is not authorized to use the authorization_code grant"), nil
	case q.Get("redirect_uri") == "" || !RedirectRegistered(client.RedirectUris, q.Get("redirect_uri")):
		return nil, s.errorPage("invalid_redirect", "invalid redirect uri"), nil
	}
	return client, "", nil
}

// requestParams checks the scopes, the resource and the PKCE of a request, with the redirect address already
// trusted: a failure goes back to the client. It sets the defaults of scope and resource on q.
func (s *Service) requestParams(ctx context.Context, q url.Values, client *GetClientRow) (authRequest, string, error) {
	fail := func(code, text string) (authRequest, string, error) {
		return authRequest{}, s.clientError(q.Get("redirect_uri"), q.Get("state"), code, text), nil
	}
	allowed := client.Scopes
	if allowed == nil {
		allowed = supportedScopes
	}
	scopes := splitScopes(q.Get("scope"))
	if bad := slices.DeleteFunc(slices.Clone(scopes), func(sc string) bool { return slices.Contains(allowed, sc) }); len(bad) > 0 {
		return fail("invalid_scope", "The following scopes are invalid: "+strings.Join(bad, ", "))
	}
	if len(scopes) == 0 {
		scopes = slices.Clone(allowed)
		q.Set("scope", strings.Join(scopes, " "))
	}
	resources := slices.DeleteFunc(slices.Clone(q["resource"]), func(r string) bool { return r == "" })
	if len(resources) == 0 {
		resources = []string{s.id.MCPResource}
	}
	q["resource"] = resources
	unlinked, err := s.unlinkedResources(ctx, client.ClientID, resources)
	if err != nil {
		return authRequest{}, "", err
	}
	switch {
	case len(unlinked) > 0:
		return fail("invalid_target", "client "+client.ClientID+" is not linked to resource(s) "+strings.Join(unlinked, ", "))
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") == "":
		return fail("invalid_request", "pkce is required for this client")
	case q.Get("code_challenge_method") != "S256":
		return fail("invalid_request", "invalid code_challenge method, only S256 is supported")
	}
	return authRequest{q: q, clientID: client.ClientID, scopes: scopes, resources: resources}, "", nil
}

// unlinkedResources returns the resources the client has no link to: the server only issues tokens for the
// resources a client is linked to.
func (s *Service) unlinkedResources(ctx context.Context, clientID string, resources []string) ([]string, error) {
	var out []string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		for _, r := range resources {
			linked, err := clientLinkedTx(ctx, tx, clientID, r)
			if err != nil {
				return err
			}
			if !linked {
				out = append(out, r)
			}
		}
		return nil
	})
	return out, err
}

// afterChecks goes on with a valid request: login, the organization step, the consent, and the code.
func (s *Service) afterChecks(ctx context.Context, in AuthorizeRequest, req authRequest) (string, error) {
	sess := in.Session
	if sess == nil {
		return s.page(loginPath, req.q, ""), nil
	}
	if !in.PostDone && !in.Continuation {
		var orgs int64
		if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
			orgs, err = countLiveOrganizationsTx(ctx, tx, sess.UserID)
			return err
		}); err != nil {
			return "", err
		}
		if orgs > 1 {
			return s.page(ConsentPath, req.q, ""), nil
		}
	}
	ref, err := s.consentOrganization(ctx, sess)
	if err != nil {
		return "", err
	}
	var consent FindConsentRow
	var none bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		consent, err = consentOfTx(ctx, tx, sess.UserID, req.clientID, &ref)
		if errors.Is(err, errGone) {
			none, err = true, nil
		}
		return err
	}); err != nil {
		return "", err
	}
	if none || !scopesWithin(req.scopes, consent.Scopes) || !scopesWithin(req.resources, consent.Resources) {
		return s.page(ConsentPath, req.q, sess.ID), nil
	}
	return s.issueCode(ctx, req.q, req.scopes, req.resources, *sess, ref)
}

func clientGrants(grants []string, want string) bool {
	if grants == nil {
		grants = []string{"authorization_code"}
	}
	return slices.Contains(grants, want)
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, items := range v {
		out[k] = slices.Clone(items)
	}
	return out
}

// consentOrganization is the organization a consent binds to: the active organization of the session, as long as
// the user is a live member of it. FORBIDDEN (a 403 with a message) otherwise.
func (s *Service) consentOrganization(ctx context.Context, sess *Session) (string, error) {
	if sess.ActiveOrganizationID == "" {
		return "", &Refusal{Status: 403, Description: "Choose an organization before approving the app"}
	}
	var out string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		m, err := membershipOfTx(ctx, tx, sess.UserID, sess.ActiveOrganizationID)
		if errors.Is(err, errGone) || (err == nil && m.Deleted) {
			return &Refusal{Status: 403, Description: "Not a member of the chosen organization"}
		}
		out = sess.ActiveOrganizationID
		return err
	})
	return out, err
}

// codeValue is the value of an authorization code row, in the format of the oauth-provider plugin.
type codeValue struct {
	Type        string         `json:"type"`
	Query       map[string]any `json:"query"`
	UserID      string         `json:"userId"`
	SessionID   string         `json:"sessionId"`
	ReferenceID string         `json:"referenceId"`
	AuthTime    int64          `json:"authTime"`
	Resource    []string       `json:"resource"`
}

func (s *Service) issueCode(ctx context.Context, q url.Values, scopes, resources []string, sess Session, ref string) (string, error) {
	code, err := Random(32, Alphanumeric)
	if err != nil {
		return "", err
	}
	id, err := Random(32, Alphanumeric)
	if err != nil {
		return "", err
	}
	query := map[string]any{}
	for k, items := range q {
		if len(items) > 0 {
			query[k] = items[0]
		}
	}
	query["scope"] = strings.Join(scopes, " ")
	query["resource"] = resources
	value, err := json.Marshal(codeValue{Type: "authorization_code", Query: query, UserID: sess.UserID, SessionID: sess.ID,
		ReferenceID: ref, AuthTime: sess.CreatedAt.UnixMilli(), Resource: resources})
	if err != nil {
		return "", err
	}
	now := s.now()
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return insertVerificationTx(ctx, tx, InsertVerificationParams{ID: id, Identifier: Hash(code), Value: string(value), ExpiresAt: now.Add(codeTTL), Now: now})
	}); err != nil {
		return "", err
	}
	u, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		return "", err
	}
	out := u.Query()
	out.Set("code", code)
	if st := q.Get("state"); st != "" {
		out.Set("state", st)
	}
	out.Set("iss", s.id.Issuer)
	u.RawQuery = out.Encode()
	return u.String(), nil
}

// ConsentRequest is the answer of the user on the consent page.
type ConsentRequest struct {
	Accept     bool
	Scope      string
	OAuthQuery string
	Session    *Session
}

func (s *Service) verified(raw string) (SignedQuery, error) {
	if raw == "" {
		return SignedQuery{}, refuse("invalid_request", "missing oauth query")
	}
	sq, ok := VerifyQuery(s.secret, raw, s.now())
	if !ok {
		return SignedQuery{}, refuse("invalid_request", "invalid signature")
	}
	return sq, nil
}

var errUnauthorized = &Refusal{Status: 401, Description: "Unauthorized"}

// Consent records or refuses the consent of the user and goes on with the authorization.
func (s *Service) Consent(ctx context.Context, in ConsentRequest) (string, error) {
	sq, err := s.verified(in.OAuthQuery)
	if err != nil {
		return "", err
	}
	q := sq.Params
	original := splitScopes(q.Get("scope"))
	requested := splitScopes(in.Scope)
	if in.Scope != "" && !scopesWithin(requested, original) {
		return "", refuse("invalid_request", "Scope not originally requested")
	}
	if !in.Accept {
		return s.deniedURL(ctx, q)
	}
	sess := in.Session
	if sess == nil {
		return "", errUnauthorized
	}
	ref, err := s.consentOrganization(ctx, sess)
	if err != nil {
		return "", err
	}
	granted := original
	if in.Scope != "" {
		granted = requested
	}
	resources := q["resource"]
	clientID := q.Get("client_id")
	now := s.now()
	id, err := Random(32, Alphanumeric)
	if err != nil {
		return "", err
	}
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		existing, err := consentOfTx(ctx, tx, sess.UserID, clientID, &ref)
		if errors.Is(err, errGone) {
			return insertConsentTx(ctx, tx, InsertConsentParams{ID: id, ClientID: clientID, UserID: &sess.UserID, ReferenceID: &ref,
				Resources: resources, Scopes: granted, Now: now})
		}
		if err != nil {
			return err
		}
		return updateConsentTx(ctx, tx, UpdateConsentParams{ID: existing.ID, Resources: resources, Scopes: granted, Now: now})
	}); err != nil {
		return "", err
	}
	if in.Scope != "" {
		q.Set("scope", strings.Join(granted, " "))
	}
	return s.Authorize(ctx, AuthorizeRequest{Params: q, Session: sess, PostDone: sq.PostDoneFor != "" && sq.PostDoneFor == sess.ID})
}

// deniedURL answers a refused consent: the client gets access_denied when the redirect address is one it registered.
func (s *Service) deniedURL(ctx context.Context, q url.Values) (string, error) {
	var registered []string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		c, err := clientByIDTx(ctx, tx, q.Get("client_id"))
		registered = c.RedirectUris
		if errors.Is(err, errGone) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", err
	}
	if redirect := q.Get("redirect_uri"); redirect != "" && RedirectRegistered(registered, redirect) {
		return s.clientError(redirect, q.Get("state"), "access_denied", "User denied access"), nil
	}
	return s.errorPage("access_denied", "User denied access"), nil
}

// Continue goes on with the authorization after the organization step.
func (s *Service) Continue(ctx context.Context, oauthQuery string, sess *Session) (string, error) {
	sq, err := s.verified(oauthQuery)
	if err != nil {
		return "", err
	}
	if sess == nil {
		return "", errUnauthorized
	}
	return s.Authorize(ctx, AuthorizeRequest{Params: sq.Params, Session: sess, PostDone: sq.PostDoneFor != "" && sq.PostDoneFor == sess.ID, Continuation: true})
}

var _ = time.Second
