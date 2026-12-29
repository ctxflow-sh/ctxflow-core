package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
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
	// IssuedAt is when the signed query of the request was issued (zero for a request that came with none). A session
	// that started after it satisfies prompt=login and max_age: that is how a request resumes after the sign-in.
	IssuedAt time.Time
	// approved is true when the user has just answered the consent page. Only Consent sets it: it is never read
	// from a request.
	approved bool
}

func (s *Service) errorPage(code, description string) string {
	return s.id.Base() + "/api/auth/error?" + url.Values{"error": {code}, "error_description": {description}}.Encode()
}

// clientError redirects to the client with an authorization error (RFC 6749 4.1.2.1, RFC 9207 iss).
func (s *Service) clientError(redirect, state, code, description string) string {
	u, err := url.Parse(redirect)
	if err != nil || !IsAbsoluteRedirectURI(redirect) {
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
	prompts   map[string]bool
	// maxAge is the max_age asked for, or -1.
	maxAge int
}

// RequestOf builds the authorization request of a browser that came to the authorize address with a query. When the
// query is one this server signed (the login page resumes it) and the signature holds, the request carries what the
// signature proves: when it was issued and the organization step. The parameters of the signature never reach the
// request, signed or not.
func (s *Service) RequestOf(rawQuery string, sess *Session) AuthorizeRequest {
	in := AuthorizeRequest{Session: sess}
	if sq, ok := VerifyQuery(s.secret, rawQuery, s.now()); ok {
		in.Params, in.IssuedAt = sq.Params, sq.IssuedAt
		in.PostDone = sess != nil && sq.PostDoneFor != "" && sq.PostDoneFor == sess.ID
		return in
	}
	in.Params, _ = url.ParseQuery(rawQuery)
	for _, k := range []string{paramSig, paramExp, paramIssued, paramPostDone} {
		in.Params.Del(k)
	}
	return in
}

// Authorize runs the authorization request and returns where to send the browser: the client with a code or an
// error, the login page, the consent page, or the error page. A *RefusalError is an answer with no redirect.
func (s *Service) Authorize(ctx context.Context, in AuthorizeRequest) (string, error) {
	q := cloneValues(in.Params)
	client, early, err := s.requestClient(ctx, q)
	if err != nil || early != "" {
		return early, err
	}
	prompts, maxAge, early := s.requestInteraction(q)
	if early != "" {
		return early, nil
	}
	req, early, err := s.requestParams(ctx, q, client)
	if err != nil || early != "" {
		return early, err
	}
	req.prompts, req.maxAge = prompts, maxAge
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
	case q.Get("redirect_uri") == "" || !IsAbsoluteRedirectURI(q.Get("redirect_uri")) || !RedirectRegistered(client.RedirectUris, q.Get("redirect_uri")):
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
	}
	// One scope parameter goes on to the pages, so they show the scopes this request is checked with.
	q.Set("scope", strings.Join(scopes, " "))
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
	case slices.Contains(resources, s.id.APIResource) && !slices.Contains(scopes, ScopeAPI):
		return fail("invalid_scope", "the resource "+s.id.APIResource+" needs the scope "+ScopeAPI)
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

// requestInteraction reads prompt and max_age. A bad value goes back to the client, as the query schema of the plugin
// does; select_account is not supported (there is no account picker).
func (s *Service) requestInteraction(q url.Values) (map[string]bool, int, string) {
	redirect, state := q.Get("redirect_uri"), q.Get("state")
	prompts := map[string]bool{}
	if q.Has("prompt") {
		var err error
		if prompts, err = ParsePrompt(q.Get("prompt")); err != nil {
			return nil, 0, s.clientError(redirect, state, "invalid_request", err.Error())
		}
	}
	maxAge := -1
	if q.Has("max_age") {
		var err error
		if maxAge, err = ParseMaxAge(q.Get("max_age")); err != nil {
			return nil, 0, s.clientError(redirect, state, "invalid_request", err.Error())
		}
	}
	if prompts["select_account"] {
		return nil, 0, s.errorPage("unsupported_prompt_select_account", "unsupported prompt type")
	}
	return prompts, maxAge, ""
}

// loginStep decides whether the user must sign in (again): there is no session, the session is older than max_age, or
// the request asks for login or create. A session that started after the signed query was issued has just signed in
// for this request, so its login prompt and max_age are done and leave the query. A non-empty answer ends the request.
func (s *Service) loginStep(in AuthorizeRequest, req *authRequest) string {
	sess := in.Session
	fresh := sess != nil && !in.IssuedAt.IsZero() && !sess.CreatedAt.Before(in.IssuedAt)
	if fresh {
		removePrompt(req.q, "login")
		removePrompt(req.q, "create")
		delete(req.prompts, "login")
		delete(req.prompts, "create")
		req.q.Del("max_age")
		req.maxAge = -1
	}
	aged := sess != nil && req.maxAge >= 0 && !WithinMaxAge(sess.CreatedAt, req.maxAge, s.now())
	if sess != nil && !aged && !req.prompts["login"] && !req.prompts["create"] {
		req.q.Del("max_age")
		return ""
	}
	if req.prompts["none"] {
		return s.clientError(req.q.Get("redirect_uri"), req.q.Get("state"), "login_required", "authentication required")
	}
	return s.page(loginPath, req.q, "")
}

// removePrompt takes one value out of the prompt parameter (removePromptFromQuery of the plugin).
func removePrompt(q url.Values, prompt string) {
	var keep []string
	for p := range strings.SplitSeq(q.Get("prompt"), " ") {
		if p != prompt && p != "" {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		q.Del("prompt")
		return
	}
	q.Set("prompt", strings.Join(keep, " "))
}

// organizationStep sends a user with several organizations to the page that picks one. A non-empty answer ends the
// request.
func (s *Service) organizationStep(ctx context.Context, in AuthorizeRequest, req authRequest) (string, error) {
	if in.PostDone || in.Continuation {
		return "", nil
	}
	var orgs int64
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		orgs, err = countLiveOrganizationsTx(ctx, tx, in.Session.UserID)
		return err
	}); err != nil || orgs <= 1 {
		return "", err
	}
	if req.prompts["none"] {
		code, text := "interaction_required", "End-User interaction is required"
		if slices.Contains(req.scopes, ScopeAPI) {
			code, text = "consent_required", "End-User consent is required"
		}
		return s.clientError(req.q.Get("redirect_uri"), req.q.Get("state"), code, text), nil
	}
	return s.page(ConsentPath, req.q, ""), nil
}

// coveringConsent is the id of the consent by which the user approved this client in this organization for all the
// scopes and resources; "" when there is none.
func (s *Service) coveringConsent(ctx context.Context, sess *Session, ref string, req authRequest) (string, error) {
	var consent FindConsentRow
	var none bool
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		consent, err = consentOfTx(ctx, tx, sess.UserID, req.clientID, &ref)
		if errors.Is(err, errGone) {
			none, err = true, nil
		}
		return err
	}); err != nil || none || !scopesWithin(req.scopes, consent.Scopes) || !scopesWithin(req.resources, consent.Resources) {
		return "", err
	}
	return consent.ID, nil
}

// consented is the id of the consent the code may be issued under without the consent page; "" when the page must be
// shown. A request for the API also needs the answer the user has just given, because a stored consent never stands
// for it.
func (s *Service) consented(ctx context.Context, in AuthorizeRequest, ref string, req authRequest) (string, error) {
	// An account that may not approve gets no code under a stored consent either: the consent page tells it why.
	if auth.RequireConfirmedEmail(s.cfg.ConfirmEmail, in.Session.EmailVerified) != nil {
		return "", nil
	}
	if req.prompts["consent"] || (!in.approved && slices.Contains(req.scopes, ScopeAPI)) {
		return "", nil
	}
	return s.coveringConsent(ctx, in.Session, ref, req)
}

// afterChecks goes on with a valid request: login, the organization step, the consent, and the code.
func (s *Service) afterChecks(ctx context.Context, in AuthorizeRequest, req authRequest) (string, error) {
	if early := s.loginStep(in, &req); early != "" {
		return early, nil
	}
	sess := in.Session
	if early, err := s.organizationStep(ctx, in, req); err != nil || early != "" {
		return early, err
	}
	ref, err := s.consentOrganization(ctx, sess)
	if err != nil {
		return "", err
	}
	consentID, err := s.consented(ctx, in, ref, req)
	if err != nil {
		return "", err
	}
	switch {
	case consentID != "":
		return s.issueCode(ctx, req, *sess, ref, consentID)
	case req.prompts["none"]:
		return s.clientError(req.q.Get("redirect_uri"), req.q.Get("state"), "consent_required", "End-User consent is required"), nil
	}
	return s.page(ConsentPath, req.q, sess.ID), nil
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
		return "", &RefusalError{Status: 403, Description: "Choose an organization before approving the app"}
	}
	var out string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		m, err := membershipOfTx(ctx, tx, sess.UserID, sess.ActiveOrganizationID)
		if errors.Is(err, errGone) || (err == nil && m.Deleted) {
			return &RefusalError{Status: 403, Description: "Not a member of the chosen organization"}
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
	ConsentID   string         `json:"consentId"`
}

func (s *Service) issueCode(ctx context.Context, req authRequest, sess Session, ref, consentID string) (string, error) {
	q, scopes, resources := req.q, req.scopes, req.resources
	redirect := q.Get("redirect_uri")
	if !IsAbsoluteRedirectURI(redirect) {
		return s.errorPage("invalid_redirect", "invalid redirect uri"), nil
	}
	code, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return "", err
	}
	id, err := randx.String(32, randx.Alphanumeric)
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
	value, err := json.Marshal(codeValue{
		Type: "authorization_code", Query: query, UserID: sess.UserID, SessionID: sess.ID,
		ReferenceID: ref, AuthTime: sess.CreatedAt.UnixMilli(), Resource: resources, ConsentID: consentID,
	})
	if err != nil {
		return "", err
	}
	now := s.now()
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return insertVerificationTx(ctx, tx, InsertVerificationParams{ID: id, Identifier: secretbox.SHA256Base64(code), Value: string(value), ExpiresAt: now.Add(codeTTL), Now: now})
	}); err != nil {
		return "", err
	}
	u, err := url.Parse(redirect)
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

var errUnauthorized = &RefusalError{Status: 401, Description: "Unauthorized"}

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
	again := AuthorizeRequest{Params: q, Session: sess, PostDone: sq.PostDoneFor != "" && sq.PostDoneFor == sess.ID, IssuedAt: sq.IssuedAt}
	// A login prompt the session has not satisfied sends the request back through the sign-in, not to a consent.
	if prompts, err := ParsePrompt(q.Get("prompt")); err == nil && prompts["login"] && (sq.IssuedAt.IsZero() || sess.CreatedAt.Before(sq.IssuedAt)) {
		return s.Authorize(ctx, again)
	}
	if err := auth.RequireConfirmedEmail(s.cfg.ConfirmEmail, sess.EmailVerified); err != nil {
		return "", err
	}
	ref, err := s.consentOrganization(ctx, sess)
	if err != nil {
		return "", err
	}
	granted := original
	if in.Scope != "" {
		granted = requested
	}
	if err := s.saveConsent(ctx, sess.UserID, q.Get("client_id"), ref, q["resource"], granted); err != nil {
		return "", err
	}
	if in.Scope != "" {
		q.Set("scope", strings.Join(granted, " "))
	}
	removePrompt(q, "consent")
	again.approved = true
	return s.Authorize(ctx, again)
}

// saveConsent records the approval of a client for an organization, or replaces the scopes and resources of the one that
// exists.
func (s *Service) saveConsent(ctx context.Context, userID, clientID, ref string, resources, scopes []string) error {
	now := s.now()
	id, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return upsertConsentTx(ctx, tx, UpsertConsentParams{
			ID: id, ClientID: clientID, UserID: &userID, ReferenceID: &ref,
			Resources: resources, Scopes: scopes, Now: now,
		})
	})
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
	return s.Authorize(ctx, AuthorizeRequest{Params: sq.Params, Session: sess, PostDone: sq.PostDoneFor != "" && sq.PostDoneFor == sess.ID, Continuation: true, IssuedAt: sq.IssuedAt})
}
