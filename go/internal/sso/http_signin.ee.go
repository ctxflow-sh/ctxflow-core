// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package sso

import (
	"context"
	"errors"
	"net/http"
	"strings"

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

// callback is what a callback brought: the stored state, once it was read, and the code.
type callback struct {
	state signInState
	code  string
}

// resolveStart checks the input and finds the organization that owns the domain of the email.
func (s *SignIn) resolveStart(ctx context.Context, in *signInInput) (license.Organization, attempt, error) {
	body := in.Body
	var err error
	switch {
	case !auth.ValidEmail(body.Email):
		err = apierr.NewInvalid("Invalid email address", "email")
	case body.CallbackURL == "":
		err = apierr.NewInvalid("Must be an address of the app", "callbackURL")
	case !auth.TrustedURL(body.CallbackURL, s.cfg.BaseURL):
		err = apierr.New(apierr.InvalidCallbackURL, "")
	case body.ErrorCallbackURL != "" && !auth.TrustedURL(body.ErrorCallbackURL, s.cfg.BaseURL):
		err = apierr.New(apierr.InvalidErrorCallbackURL, "")
	}
	if err != nil {
		return license.Organization{}, attempt{}, err
	}
	org, found, err := OrganizationForEmail(ctx, s.pool, body.Email)
	if err == nil && !found {
		err = notAvailable()
	}
	next := signInState{CallbackURL: body.CallbackURL, ErrorURL: body.ErrorCallbackURL}
	return org, attempt{email: body.Email, next: next}, err
}

func (s *SignIn) start(ctx context.Context, org license.Organization, a attempt) (*signInOutput, error) {
	authURL, state, err := s.Begin(ctx, org, a.email, a.next)
	if err != nil {
		return nil, err
	}
	names := auth.CookieNamesFor(s.cfg.BaseURL)
	return &signInOutput{
		SetCookie: names.SetStateCookie(s.cfg.AuthSecret, stateCookie, state, stateLifetime),
		Body:      SignInURLBody{URL: authURL},
	}, nil
}

// readCallback consumes the state, checks that it is this browser's and that the provider answered with a code.
func (s *SignIn) readCallback(r *http.Request) (license.Organization, callback, error) {
	q := r.URL.Query()
	state := q.Get("state")
	org, st, found, err := takeSignInState(r.Context(), s.accounts, state)
	out := callback{state: st, code: q.Get("code")}
	switch {
	case err != nil:
	case !found:
		err = refusedBecause(codeFailed, "unknown, used or expired state")
	case auth.CookieNamesFor(s.cfg.BaseURL).StateOf(r, s.cfg.AuthSecret, stateCookie) != state:
		err = refusedBecause(codeFailed, "the state is not the one of this browser")
	case q.Get("error") != "":
		err = refusedBecause(codeFailed, "the provider refused")
	case out.code == "":
		err = refusedBecause(codeFailed, "no code")
	}
	return org, out, err
}

// finish signs the person in and sends the browser to the app.
func (s *SignIn) finish(w http.ResponseWriter, r *http.Request, org license.Organization, c callback) {
	from := auth.ClientInfo{IP: auth.ClientIP(r, s.cfg.TrustedIPHeader), UserAgent: r.Header.Get("User-Agent")}
	names := auth.CookieNamesFor(s.cfg.BaseURL)
	session, err := s.Complete(r.Context(), org, c.state, c.code, from)
	if err != nil {
		location := s.refuse(r, org, c, err)
		if location == "" {
			api.WriteError(w, api.ErrorBody{Status: http.StatusInternalServerError, Message: "Internal server error"})
			return
		}
		w.Header().Add("Set-Cookie", names.ClearStateCookie(stateCookie))
		redirectTo(w, location)
		return
	}
	w.Header().Add("Set-Cookie", names.ClearStateCookie(stateCookie))
	for _, line := range names.SessionCookies(s.cfg.AuthSecret, session.Token, false) {
		w.Header().Add("Set-Cookie", line)
	}
	redirectTo(w, c.state.CallbackURL)
}

// refuse is where the browser goes back to with the code of the refusal; empty for anything that is not one, which is
// logged and answered with a 500.
func (s *SignIn) refuse(r *http.Request, org license.Organization, c callback, err error) string {
	code := ""
	if refused, ok := errors.AsType[*signInError](err); ok {
		code = refused.code
	} else if denied, ok := errors.AsType[*apierr.Error](err); ok && denied.Code == apierr.LicenseRequired {
		code = codeNotAvailable
	}
	if code == "" {
		s.logger.Error("sso sign-in failed", "path", r.URL.Path, "error", err.Error())
		return ""
	}
	s.logger.Info("sso sign-in refused", "tenant", org, "code", code, "error", err.Error())
	target := c.state.ErrorURL
	if target == "" {
		target = s.cfg.BaseURL + "/login"
	}
	location := auth.WithError(target, code)
	// Adding the code encodes the query again, and a path with an encoded slash is not one of the app.
	if strings.HasPrefix(location, "/") && !auth.TrustedURL(location, s.cfg.BaseURL) {
		location = s.cfg.BaseURL + location
	}
	return location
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
		Errors: []apierr.Code{
			apierr.SSONotAvailable, apierr.SSODiscoveryFailed, apierr.InvalidCallbackURL, apierr.InvalidErrorCallbackURL,
			apierr.RateLimited,
		},
	}, s.resolveStart, s.start,
		callbackPath, auth.CookieNamesFor(s.cfg.BaseURL).ClearStateCookie(stateCookie), s.readCallback, s.finish, s.refuse)
}
