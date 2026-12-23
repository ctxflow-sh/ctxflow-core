package auth

import (
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/httpserver"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// maxBody caps the body of an /api/auth request.
const maxBody = 1 << 20

// routes serves the account flows of the browser session: the
// sign-in routes, the magic link, the password change, the account delete and the social callbacks.
type routes struct {
	svc   *Accounts
	authn *Authenticator
	cfg   Config
	names CookieNames
}

// RegisterRoutes mounts the /api/auth routes of the account flows and the account operations of the
// contract (setup, join, password status and the sign-in methods) on a.
func RegisterRoutes(a *api.API, svc *Accounts, authn *Authenticator, cfg Config) {
	rt := &routes{svc: svc, authn: authn, cfg: cfg, names: CookieNamesFor(cfg.BaseURL)}
	const base = "/api/auth"
	get := func(path string, h func(http.ResponseWriter, *http.Request)) {
		api.Raw(a, http.MethodGet, base+path, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h(w, r) })
	}
	post := func(path string, h func(http.ResponseWriter, *http.Request)) {
		api.Raw(a, http.MethodPost, base+path, guard.None(), func(w http.ResponseWriter, r *http.Request, _ guard.Anonymous) { h(w, r) })
	}
	wireAuth[noBody, sessionOut](a, "getSession", http.MethodGet, "/session", "The session of the cookie, or null", sessionStatuses, rt.getSession)
	wireAuth[signUpIn, statusOut](a, "signUp", http.MethodPost, "/sign-up", "Create an account with a password and mail the link that confirms the email", bodyStatuses, rt.signUp)
	wireAuth[signInEmailIn, signInOut](a, "signInWithPassword", http.MethodPost, "/sign-in/email", "Sign in with an email and a password", bodyStatuses, rt.signInEmail)
	wireAuth[noBody, successOut](a, "signOut", http.MethodPost, "/sign-out", "End the session of the cookie", signOutStatuses, rt.signOut)
	wireAuth[changePasswordIn, tokenOut](a, "changePassword", http.MethodPost, "/change-password", "Set a new password and end the other sessions", bodyStatuses, rt.changePassword)
	wireAuth[magicLinkIn, statusOut](a, "requestMagicLink", http.MethodPost, "/sign-in/magic-link", "Mail a sign-in link", bodyStatuses, rt.requestMagicLink)
	get("/magic-link/verify", rt.verifyMagicLink)
	wireAuth[deleteUserIn, messageOut](a, "requestAccountDelete", http.MethodPost, "/delete-user", "Mail the link that confirms the delete of the account", bodyStatuses, rt.deleteUser)
	get("/delete-user/callback", rt.deleteUserCallback)
	wireAuth[signInSocialIn, socialStartOut](a, "signInWithProvider", http.MethodPost, "/sign-in/social", "Start a sign-in with Google or GitHub", bodyStatuses, rt.signInSocial)
	get("/callback/{provider}", rt.socialCallback)
	get("/error", rt.errorPage)
	wireAuth[requestPasswordResetIn, statusOut](a, "requestPasswordReset", http.MethodPost, "/request-password-reset", "Mail a link to set a new password", bodyStatuses, rt.requestPasswordReset)
	wireAuth[resetPasswordIn, tokenOut](a, "resetPassword", http.MethodPost, "/reset-password", "Set a new password with a reset token and sign in", bodyStatuses, rt.resetPassword)
	wireAuth[noBody, statusOut](a, "sendVerificationEmail", http.MethodPost, "/send-verification-email", "Mail a new link to confirm the email of the session", bodyStatuses, rt.sendVerificationEmail)
	get("/verify-email", rt.verifyEmail)
	// Endpoints that stay closed whatever the sign-in methods: the account is created only by setup and join.
	for _, path := range []string{"/sign-up/email", "/verify-password"} {
		post(path, notFound)
	}
	get("/reset-password/{token}", notFound)
	registerAccountOperations(a, svc, rt)
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeFailure(w, failure(http.StatusNotFound, "", "Not found"))
}

// fail answers a use-case error: a FailureError, anything else as a logged 500.
func (rt *routes) fail(w http.ResponseWriter, r *http.Request, err error) {
	if f, ok := errors.AsType[*FailureError](err); ok {
		writeFailure(w, f)
		return
	}
	// A rule of ctxflow (the sole-owner refusal of the account delete): its status and message, no code.
	var de *apierr.Error
	if errors.As(err, &de) && (de.Code == apierr.Conflict || de.Code == apierr.Forbidden) {
		writeFailure(w, failure(apierr.Status(de.Code), "", de.Message))
		return
	}
	if errors.As(err, &de) && de.Code == apierr.Unavailable {
		writeFailure(w, failure(http.StatusServiceUnavailable, "UNAVAILABLE", de.Message))
		return
	}
	rt.svc.log.Error("auth: request failed", "path", r.URL.Path, "error", err.Error())
	writeFailure(w, failure(http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error"))
}

// decodeBody reads a JSON body into v; an empty body leaves v as it is.
func decodeBody(r *http.Request, v any) *FailureError {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return failure(http.StatusRequestEntityTooLarge, "", "Payload too large")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if ct := strings.ToLower(r.Header.Get("Content-Type")); !strings.HasPrefix(ct, "application/json") {
		return failure(http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return failure(http.StatusBadRequest, "VALIDATION_ERROR", "Invalid JSON body")
	}
	return nil
}

// missing is the refusal of a required body field that is absent.
func missing(field string) *FailureError {
	return failure(http.StatusBadRequest, "VALIDATION_ERROR", "[body."+field+"] Invalid input: expected string, received undefined")
}

// untrusted refuses callback URLs that do not belong to the app.
func (rt *routes) untrusted(urls map[string]string) *FailureError {
	for _, name := range []string{"callbackURL", "newUserCallbackURL", "errorCallbackURL"} {
		if u := urls[name]; u != "" && !TrustedURL(u, rt.cfg.BaseURL) {
			return failure(http.StatusForbidden, "INVALID_"+map[string]string{
				"callbackURL": "CALLBACK_URL", "newUserCallbackURL": "NEW_USER_CALLBACK_URL", "errorCallbackURL": "ERROR_CALLBACK_URL",
			}[name], "Invalid "+name)
		}
	}
	return nil
}

type userJSON struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Email         string  `json:"email"`
	EmailVerified bool    `json:"emailVerified"`
	Image         *string `json:"image" nullable:"true"`
	CreatedAt     string  `json:"createdAt" format:"date-time"`
	UpdatedAt     string  `json:"updatedAt" format:"date-time"`
}

func userOf(u User) userJSON {
	return userJSON{ID: u.ID, Name: u.Name, Email: u.Email, EmailVerified: u.EmailVerified, Image: u.Image, CreatedAt: wire.ISO(u.CreatedAt), UpdatedAt: wire.ISO(u.UpdatedAt)}
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type sessionJSON struct {
	ID                   string  `json:"id"`
	ExpiresAt            string  `json:"expiresAt" format:"date-time"`
	Token                string  `json:"token"`
	CreatedAt            string  `json:"createdAt" format:"date-time"`
	UpdatedAt            string  `json:"updatedAt" format:"date-time"`
	IPAddress            *string `json:"ipAddress" nullable:"true"`
	UserAgent            *string `json:"userAgent" nullable:"true"`
	UserID               string  `json:"userId"`
	ActiveOrganizationID *string `json:"activeOrganizationId" nullable:"true"`
}

// getSession answers the session of the cookie, or null.
func (rt *routes) getSession(w http.ResponseWriter, r *http.Request) {
	sess, err := rt.authn.session(r)
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && de.Code == apierr.Unauthorized {
			if _, cookieErr := r.Cookie(rt.names.Session); cookieErr == nil {
				rt.setCookies(w, rt.names.ClearCookies())
			}
			httpserver.WriteJSON(w, http.StatusOK, nil)
			return
		}
		rt.fail(w, r, err)
		return
	}
	user := User{ID: sess.UserID, Name: sess.UserName, Email: sess.Email, EmailVerified: sess.EmailVerified, Image: orNil(sess.UserImage), CreatedAt: sess.UserCreatedAt, UpdatedAt: sess.UserUpdatedAt}
	httpserver.WriteJSON(w, http.StatusOK, sessionBody{
		Session: sessionJSON{
			ID: sess.ID, ExpiresAt: wire.ISO(sess.ExpiresAt), Token: sess.Token, CreatedAt: wire.ISO(sess.CreatedAt), UpdatedAt: wire.ISO(sess.UpdatedAt),
			IPAddress: orNil(sess.IPAddress), UserAgent: orNil(sess.UserAgent), UserID: sess.UserID, ActiveOrganizationID: orNil(sess.ActiveOrganizationID),
		},
		User: userOf(user),
	})
}

func (rt *routes) setCookies(w http.ResponseWriter, lines []string) {
	for _, l := range lines {
		w.Header().Add("Set-Cookie", l)
	}
}

func (rt *routes) client(r *http.Request) ClientInfo {
	return ClientInfo{IP: ClientIP(r, rt.cfg.TrustedIPHeader), UserAgent: r.Header.Get("User-Agent")}
}

func (rt *routes) passwordOn() bool { return rt.svc.cfg.Methods.Has(MethodPassword) }

// signInEmail signs in with email and password.
func (rt *routes) signInEmail(w http.ResponseWriter, r *http.Request) {
	if !rt.passwordOn() {
		notFound(w, r)
		return
	}
	var body signInEmailBody
	if f := decodeBody(r, &body); f != nil {
		writeFailure(w, f)
		return
	}
	if body.Email == nil || body.Password == nil {
		writeFailure(w, missing(map[bool]string{true: "email", false: "password"}[body.Email == nil]))
		return
	}
	if f := rt.untrusted(map[string]string{"callbackURL": body.CallbackURL}); f != nil {
		writeFailure(w, f)
		return
	}
	remember := body.RememberMe == nil || *body.RememberMe
	ns, err := rt.svc.SignInEmail(r.Context(), SignInEmailInput{Email: *body.Email, Password: *body.Password, RememberMe: remember, Client: rt.client(r)})
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	rt.setCookies(w, rt.names.SessionCookies(rt.cfg.Secret, ns.Token, ns.DontRemember))
	out := signInBody{Redirect: body.CallbackURL != "", Token: ns.Token, URL: body.CallbackURL, User: userOf(ns.User)}
	if body.CallbackURL != "" {
		w.Header().Set("Location", body.CallbackURL)
	}
	httpserver.WriteJSON(w, http.StatusOK, out)
}

// signOut ends the session of the cookie and clears the cookies.
func (rt *routes) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(rt.names.Session); err == nil {
		if token, ok := verifyCookie(rt.cfg.Secret, c.Value); ok {
			if err := rt.svc.SignOut(r.Context(), token); err != nil {
				// The session is still on the server: say so, so the client does not take itself for signed out.
				rt.setCookies(w, rt.names.ClearCookies())
				rt.fail(w, r, err)
				return
			}
		}
	}
	rt.setCookies(w, rt.names.ClearCookies())
	httpserver.WriteJSON(w, http.StatusOK, successBody{Success: true})
}

// changePassword sets a new password, ends every other session and signs this browser in again.
func (rt *routes) changePassword(w http.ResponseWriter, r *http.Request) {
	if !rt.passwordOn() {
		notFound(w, r)
		return
	}
	var body changePasswordBody
	if f := decodeBody(r, &body); f != nil {
		writeFailure(w, f)
		return
	}
	if body.Current != nil && body.New != nil && *body.Current == *body.New {
		writeFailure(w, failure(http.StatusBadRequest, "PASSWORD_UNCHANGED", "The new password is the same as the current one."))
		return
	}
	sess, err := rt.authn.session(r)
	if err != nil {
		rt.sessionFailure(w, r, err)
		return
	}
	if body.Current == nil || body.New == nil {
		writeFailure(w, missing(map[bool]string{true: "newPassword", false: "currentPassword"}[body.New == nil]))
		return
	}
	ns, err := rt.svc.ChangePassword(r.Context(), ChangePasswordInput{UserID: sess.UserID, Current: *body.Current, New: *body.New, Client: rt.client(r)})
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	rt.answerNewSession(w, ns)
}

// sessionFailure answers a refused session: 401.
func (rt *routes) sessionFailure(w http.ResponseWriter, r *http.Request, err error) {
	var de *apierr.Error
	if errors.As(err, &de) && de.Code == apierr.Unauthorized {
		writeFailure(w, errUnauthorized)
		return
	}
	rt.fail(w, r, err)
}

// requestMagicLink mails a sign-in link.
func (rt *routes) requestMagicLink(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.cfg.Methods.Has(MethodMagicLink) {
		notFound(w, r)
		return
	}
	var body magicLinkBody
	if f := decodeBody(r, &body); f != nil {
		writeFailure(w, f)
		return
	}
	if body.Email == nil {
		writeFailure(w, missing("email"))
		return
	}
	if !ValidEmail(*body.Email) {
		writeFailure(w, failure(http.StatusBadRequest, "VALIDATION_ERROR", "[body.email] Invalid email address"))
		return
	}
	if f := rt.untrusted(map[string]string{"callbackURL": body.CallbackURL, "newUserCallbackURL": body.NewUserCallbackURL, "errorCallbackURL": body.ErrorCallbackURL}); f != nil {
		writeFailure(w, f)
		return
	}
	if !ValidIntent(body.Intent) {
		writeFailure(w, errInvalidIntent)
		return
	}
	err := rt.svc.RequestMagicLink(r.Context(), MagicLinkInput{
		Email: *body.Email, Name: body.Name, CallbackURL: body.CallbackURL, NewUserCallbackURL: body.NewUserCallbackURL, ErrorURL: body.ErrorCallbackURL,
		Intent: Intent(body.Intent),
	})
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, statusBody{Status: true})
}

// redirect answers 302 to location.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// verifyMagicLink consumes the token of a link and signs in.
func (rt *routes) verifyMagicLink(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.cfg.Methods.Has(MethodMagicLink) {
		notFound(w, r)
		return
	}
	q := r.URL.Query()
	if f := rt.untrusted(map[string]string{"callbackURL": q.Get("callbackURL"), "newUserCallbackURL": q.Get("newUserCallbackURL"), "errorCallbackURL": q.Get("errorCallbackURL")}); f != nil {
		writeFailure(w, f)
		return
	}
	token := q.Get("token")
	if token == "" {
		writeFailure(w, missing("token"))
		return
	}
	if f := rt.untrusted(map[string]string{
		"callbackURL": q.Get("callbackURL"), "newUserCallbackURL": q.Get("newUserCallbackURL"), "errorCallbackURL": q.Get("errorCallbackURL"),
	}); f != nil {
		writeFailure(w, f)
		return
	}
	base := rt.cfg.BaseURL + "/api/auth"
	callback := resolveURL(orDefault(q.Get("callbackURL"), "/"), base)
	errorURL := resolveURL(orDefault(q.Get("errorCallbackURL"), loginErrorURL(callback)), base)
	res, err := rt.svc.VerifyMagicLink(r.Context(), token, rt.client(r))
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	if res.Error != "" {
		pairs := []string{"error", res.Error}
		if res.Description != "" {
			pairs = append(pairs, "error_description", res.Description)
		}
		redirect(w, withQuery(errorURL, pairs...))
		return
	}
	rt.setCookies(w, rt.names.SessionCookies(rt.cfg.Secret, res.Session.Token, false))
	if q.Get("callbackURL") == "" {
		httpserver.WriteJSON(w, http.StatusOK, tokenBody{res.Session.Token, userOf(res.Session.User)})
		return
	}
	if res.IsNew {
		redirect(w, resolveURL(orDefault(q.Get("newUserCallbackURL"), callback), base))
		return
	}
	redirect(w, callback)
}

// loginErrorURL is where a refused link goes when the link names no error page: the sign-in page, which shows the error
// and, once the user signs in, lands on the page the link was for. The callback itself is no place for an error: a
// visitor without a session is sent to sign in from there and the error is lost.
func loginErrorURL(callback string) string {
	u, err := url.Parse(callback)
	if err != nil || (u.Path == "" || u.Path == "/") && u.RawQuery == "" {
		return "/login"
	}
	return "/login?next=" + url.QueryEscape(u.RequestURI())
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// userOfSession is the user a session belongs to.
func userOfSession(s Session) User {
	return User{ID: s.UserID, Name: s.UserName, Email: s.Email, EmailVerified: s.EmailVerified, Image: orNil(s.UserImage), CreatedAt: s.UserCreatedAt, UpdatedAt: s.UserUpdatedAt}
}

// deleteUser mails the link that confirms the delete of the account.
func (rt *routes) deleteUser(w http.ResponseWriter, r *http.Request) {
	if !rt.svc.mailer.Configured() {
		writeFailure(w, errDeleteNoMail)
		return
	}
	var body deleteUserBody
	if f := decodeBody(r, &body); f != nil {
		writeFailure(w, f)
		return
	}
	sess, err := rt.authn.session(r)
	if err != nil {
		rt.sessionFailure(w, r, err)
		return
	}
	if f := rt.untrusted(map[string]string{"callbackURL": body.CallbackURL}); f != nil {
		writeFailure(w, f)
		return
	}
	if err := rt.svc.DeleteRequest(r.Context(), userOfSession(sess), body.CallbackURL); err != nil {
		rt.fail(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, messageBody{Success: true, Message: "Verification email sent"})
}

// deleteUserCallback deletes the account when the signed-in user opens the link they were sent.
func (rt *routes) deleteUserCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if f := rt.untrusted(map[string]string{"callbackURL": q.Get("callbackURL")}); f != nil {
		writeFailure(w, f)
		return
	}
	token := q.Get("token")
	if token == "" {
		writeFailure(w, missing("token"))
		return
	}
	sess, err := rt.authn.session(r)
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && de.Code == apierr.Unauthorized {
			writeFailure(w, failure(http.StatusNotFound, "FAILED_TO_GET_USER_INFO", "Failed to get user info"))
			return
		}
		rt.fail(w, r, err)
		return
	}
	// A link of another user is refused first and its token stays, so the real user can still use it.
	if err := rt.svc.DeleteTokenOwnedBy(r.Context(), sess.UserID, token); err != nil {
		rt.fail(w, r, err)
		return
	}
	if err := rt.svc.DeleteWithToken(r.Context(), userOfSession(sess), token); err != nil {
		rt.fail(w, r, err)
		return
	}
	rt.setCookies(w, rt.names.ClearCookies())
	if cb := q.Get("callbackURL"); cb != "" {
		redirect(w, resolveURL(cb, rt.cfg.BaseURL+"/api/auth"))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, messageBody{Success: true, Message: "User deleted"})
}

// signInSocial starts a sign-in with a provider.
func (rt *routes) signInSocial(w http.ResponseWriter, r *http.Request) {
	var body signInSocialBody
	if f := decodeBody(r, &body); f != nil {
		writeFailure(w, f)
		return
	}
	if body.Provider == nil {
		writeFailure(w, missing("provider"))
		return
	}
	if f := rt.untrusted(map[string]string{"callbackURL": body.CallbackURL, "newUserCallbackURL": body.NewUserCallbackURL, "errorCallbackURL": body.ErrorCallbackURL}); f != nil {
		writeFailure(w, f)
		return
	}
	if !ValidIntent(body.Intent) {
		writeFailure(w, errInvalidIntent)
		return
	}
	authURL, state, err := rt.svc.SocialStart(r.Context(), SocialStartInput{
		Provider: *body.Provider, CallbackURL: body.CallbackURL, ErrorURL: body.ErrorCallbackURL, NewUserURL: body.NewUserCallbackURL,
		Intent: Intent(body.Intent),
	})
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	w.Header().Add("Set-Cookie", cookieLine(rt.names.oauthStateCookie(), url.QueryEscape(SignValue(rt.cfg.Secret, state)), int(oauthStateLifetime.Seconds()), rt.names.Secure))
	if !body.DisableRedirect {
		w.Header().Set("Location", authURL)
	}
	httpserver.WriteJSON(w, http.StatusOK, socialStartBody{authURL, !body.DisableRedirect})
}

// socialCallback finishes a sign-in with a provider and sends the browser on.
func (rt *routes) socialCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var cookieState string
	if c, err := r.Cookie(rt.names.oauthStateCookie()); err == nil {
		cookieState, _ = verifyCookie(rt.cfg.Secret, c.Value)
	}
	res, err := rt.svc.SocialCallback(r.Context(), SocialCallbackInput{
		Provider: providerParam(r), Code: q.Get("code"), State: q.Get("state"), ProviderError: q.Get("error"),
		CookieState: cookieState, Client: rt.client(r),
	})
	if err != nil {
		rt.fail(w, r, err)
		return
	}
	w.Header().Add("Set-Cookie", cookieLine(rt.names.oauthStateCookie(), "", 0, rt.names.Secure))
	if res.Error != "" {
		pairs := []string{"error", res.Error}
		if res.Description != "" {
			pairs = append(pairs, "error_description", res.Description)
		}
		if res.Email != "" {
			pairs = append(pairs, "email", res.Email)
		}
		redirect(w, withQuery(res.RedirectTo, pairs...))
		return
	}
	rt.setCookies(w, rt.names.SessionCookies(rt.cfg.Secret, res.Session.Token, false))
	redirect(w, res.RedirectTo)
}

// errorPage is the page that an OAuth failure with no error address of its own lands on.
func (rt *routes) errorPage(w http.ResponseWriter, r *http.Request) {
	code := html.EscapeString(orDefault(r.URL.Query().Get("error"), "UNKNOWN"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><title>Error</title></head><body style="font-family:sans-serif;text-align:center;margin-top:20vh"><h1>Something went wrong</h1><p>Error code: <code>`+code+`</code></p><a href="/">Go back to the app</a></body></html>`)
}
