// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package sso

import (
	"context"
	"errors"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// stateCookie names the cookie that binds a sign-in to the browser that began it.
const stateCookie = "sso_state"

// SignInBody is the body of the start of a sign-in.
type SignInBody struct {
	Email            string `json:"email" maxLength:"254"`
	CallbackURL      string `json:"callbackURL" maxLength:"2048" doc:"Where to go once signed in: a path or an address of the app."`
	ErrorCallbackURL string `json:"errorCallbackURL,omitempty" maxLength:"2048" doc:"Where to go with ?error= when the sign-in fails; /login without it."`
}

// SignInURLBody is the authorization URL of the identity provider.
type SignInURLBody struct {
	URL string `json:"url"`
}

type (
	signInInput  struct{ Body SignInBody }
	signInOutput struct {
		SetCookie string `header:"Set-Cookie"`
		Body      SignInURLBody
	}
)

// attempt is a start that has found its organization.
type attempt struct {
	email string
	next  signInState
}

// Organization is the organization that owns the domain of the email.
func (a attempt) Organization() string { return a.next.TenantID }

// callback is what a callback brought: the stored state, once it was read, and the code.
type callback struct {
	state signInState
	code  string
}

// Organization is the organization of the stored state; empty until it was read.
func (c callback) Organization() string { return c.state.TenantID }

// resolveStart checks the input and finds the organization that owns the domain of the email.
func (s *SignIn) resolveStart(ctx context.Context, in *signInInput) (attempt, error) {
	body := in.Body
	switch {
	case !auth.ValidEmail(body.Email):
		return attempt{}, apierr.NewInvalid("Invalid email address", "email")
	case body.CallbackURL == "":
		return attempt{}, apierr.NewInvalid("Must be an address of the app", "callbackURL")
	}
	urls := map[string]string{"callbackURL": body.CallbackURL, "errorCallbackURL": body.ErrorCallbackURL}
	if f := auth.Untrusted(urls, s.cfg.BaseURL); f != nil {
		return attempt{}, api.Undefined(api.ErrorBody{Status: f.Status, Code: f.Code, Message: f.Message})
	}
	tenantID, found, err := OrganizationForEmail(ctx, s.pool, body.Email)
	if err == nil && !found {
		err = notAvailable()
	}
	if err != nil {
		return attempt{}, err
	}
	next := signInState{TenantID: tenantID, CallbackURL: body.CallbackURL, ErrorURL: body.ErrorCallbackURL}
	return attempt{email: body.Email, next: next}, nil
}

func (s *SignIn) start(ctx context.Context, a attempt) (*signInOutput, error) {
	authURL, state, err := s.Begin(ctx, a.email, a.next)
	if err != nil {
		return nil, err
	}
	names := auth.CookieNamesFor(s.cfg.BaseURL)
	return &signInOutput{
		SetCookie: names.SetStateCookie(s.cfg.AuthSecret, stateCookie, state, stateLifetime),
		Body:      SignInURLBody{URL: authURL},
	}, nil
}

// readCallback consumes the state, checks that it is this browser's and that the provider answered with a code, and
// hands what it read to proceed.
func (s *SignIn) readCallback(w http.ResponseWriter, r *http.Request, proceed func(context.Context, callback)) {
	q := r.URL.Query()
	state := q.Get("state")
	st, err := s.takeSignInState(r.Context(), state)
	out := callback{state: st, code: q.Get("code")}
	switch {
	case err != nil:
	case auth.CookieNamesFor(s.cfg.BaseURL).StateOf(r, s.cfg.AuthSecret, stateCookie) != state:
		err = refusedBecause(codeFailed, "the state is not the one of this browser")
	case q.Get("error") != "":
		err = refusedBecause(codeFailed, "the provider refused")
	case out.code == "":
		err = refusedBecause(codeFailed, "no code")
	}
	if err != nil {
		s.refuse(w, r, out, err)
		return
	}
	proceed(r.Context(), out)
}

// finish signs the person in and sends the browser to the app.
func (s *SignIn) finish(w http.ResponseWriter, r *http.Request, c callback) {
	from := auth.ClientInfo{IP: auth.ClientIP(r, s.cfg.TrustedIPHeader), UserAgent: r.Header.Get("User-Agent")}
	session, err := s.Complete(r.Context(), c.state, c.code, from)
	if err != nil {
		s.refuse(w, r, c, err)
		return
	}
	names := auth.CookieNamesFor(s.cfg.BaseURL)
	w.Header().Add("Set-Cookie", names.ClearStateCookie(stateCookie))
	for _, line := range names.SessionCookies(s.cfg.AuthSecret, session.Token, false) {
		w.Header().Add("Set-Cookie", line)
	}
	redirectTo(w, c.state.CallbackURL)
}

// refuse sends the browser back with the code of the refusal; anything that is not one is a logged 500.
func (s *SignIn) refuse(w http.ResponseWriter, r *http.Request, c callback, err error) {
	code := ""
	if refused, ok := errors.AsType[*signInError](err); ok {
		code = refused.code
	} else if denied, ok := errors.AsType[*apierr.Error](err); ok && denied.Code == apierr.LicenseRequired {
		code = codeNotAvailable
	}
	if code == "" {
		s.logger.Error("sso sign-in failed", "path", r.URL.Path, "error", err.Error())
		api.WriteError(w, api.ErrorBody{Status: http.StatusInternalServerError, Message: "Internal server error"})
		return
	}
	s.logger.Info("sso sign-in refused", "tenant", c.state.TenantID, "code", code, "error", err.Error())
	target := c.state.ErrorURL
	if target == "" {
		target = s.cfg.BaseURL + "/login"
	}
	w.Header().Add("Set-Cookie", auth.CookieNamesFor(s.cfg.BaseURL).ClearStateCookie(stateCookie))
	redirectTo(w, auth.WithError(target, code))
}

func redirectTo(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

// RegisterSignIn declares the start and the callback of the sign-in on a, behind the license gate of the organization
// that owns the email.
func RegisterSignIn(a *api.API, gate license.Gate, s *SignIn) {
	license.FeatureSignIn(a, gate, license.FeatureSSO, api.Operation{
		ID: "signInWithSso", Method: http.MethodPost, Path: "/auth/sign-in/sso", Tags: []string{"Account"},
		Summary:  "Start a sign-in with the identity provider of the organization",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.SSONotAvailable, apierr.SSODiscoveryFailed, apierr.RateLimited},
	}, s.resolveStart, s.start, callbackPath, s.readCallback, s.finish, s.refuse)
}
