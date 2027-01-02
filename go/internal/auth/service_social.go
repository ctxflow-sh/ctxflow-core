package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/oauth2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
)

// oauthState is what a sign-in with a provider remembers between the redirect and the callback.
type oauthState struct {
	CallbackURL  string `json:"callbackURL"`
	CodeVerifier string `json:"codeVerifier"`
	ErrorURL     string `json:"errorURL,omitempty"`
	NewUserURL   string `json:"newUserURL,omitempty"`
	// Intent is what the sign-in is for; IntentSignIn never creates an account.
	Intent Intent `json:"intent,omitempty"`
}

// SocialStartInput is the body of POST /sign-in/social.
type SocialStartInput struct {
	Provider                          string
	CallbackURL, ErrorURL, NewUserURL string
	Intent                            Intent
}

// SocialStart stores the state of a sign-in with a provider and returns the address to send the
// browser to, and the state that goes in a cookie too.
func (s *Accounts) SocialStart(ctx context.Context, in SocialStartInput) (authURL, state string, err error) {
	p, ok := s.social(in.Provider)
	if !ok {
		return "", "", failure(404, "PROVIDER_NOT_FOUND", "Provider not found")
	}
	if state, err = randx.String(32, alphaID); err != nil {
		return "", "", err
	}
	verifier := oauth2.GenerateVerifier()
	callback := in.CallbackURL
	if callback == "" {
		callback = s.cfg.BaseURL
	}
	value, err := json.Marshal(oauthState{CallbackURL: callback, CodeVerifier: verifier, ErrorURL: in.ErrorURL, NewUserURL: in.NewUserURL, Intent: in.Intent})
	if err != nil {
		return "", "", err
	}
	id, err := NewID()
	if err != nil {
		return "", "", err
	}
	now := s.now()
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, state, string(value), now.Add(oauthStateLifetime), now)
	})
	if err != nil {
		return "", "", err
	}
	return p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), state, nil
}

func (s *Accounts) social(id string) (socialProvider, bool) {
	c, ok := s.cfg.Social[id]
	if !ok {
		return socialProvider{}, false
	}
	return newSocialProvider(id, c, s.cfg.BaseURL+"/api/auth/callback/"+id)
}

// SocialResult is the outcome of the callback of a provider: a session and where to send the
// browser, or the error to send it back with.
type SocialResult struct {
	Session    NewSession
	RedirectTo string
	// Error is set when the sign-in failed; RedirectTo is then the error page.
	Error, Description string
	// Email is the email of the provider's profile when Error is no_account, so that the sign-up can start from it.
	Email string
}

// SocialCallbackInput is the query of GET /callback/:provider.
type SocialCallbackInput struct {
	Provider, Code, State, ProviderError string
	// CookieState is the state that the browser's cookie holds.
	CookieState string
	Client      ClientInfo
}

// preflight is the error code of a callback that cannot go on: a state that is not this browser's, an
// error of the provider, or no code. It is empty when the callback may be exchanged.
func preflight(in SocialCallbackInput) string {
	switch {
	case in.CookieState == "" || in.CookieState != in.State:
		return "state_mismatch"
	case in.ProviderError != "":
		return in.ProviderError
	case in.Code == "":
		return "no_code"
	}
	return ""
}

// SocialCallback finishes a sign-in with a provider.
func (s *Accounts) SocialCallback(ctx context.Context, in SocialCallbackInput) (SocialResult, error) {
	errorPage := s.cfg.BaseURL + "/api/auth/error"
	if in.State == "" {
		return SocialResult{RedirectTo: errorPage, Error: "state_not_found"}, nil
	}
	st, err := s.takeState(ctx, in.State)
	if errors.Is(err, errGone) {
		return SocialResult{RedirectTo: errorPage, Error: "please_restart_the_process"}, nil
	}
	if err != nil {
		return SocialResult{}, err
	}
	failed := func(code, description string) SocialResult {
		target := st.ErrorURL
		if target == "" {
			target = errorPage
		}
		return SocialResult{RedirectTo: target, Error: code, Description: description}
	}
	if code := preflight(in); code != "" {
		return failed(code, ""), nil
	}
	p, ok := s.social(in.Provider)
	if !ok {
		return failed("oauth_provider_not_found", ""), nil
	}
	tok, prof, err := p.exchange(ctx, in.Code, st.CodeVerifier)
	if err != nil {
		s.log.Warn("auth: sign-in with a provider failed", "provider", in.Provider, "error", err.Error())
		return failed("unable_to_get_user_info", ""), nil
	}
	if prof.Email == "" || prof.ID == "" {
		return failed("email_not_found", ""), nil
	}
	res, isNew, err := s.signInWithProfile(ctx, in.Provider, tok, prof, st.Intent, in.Client)
	if err != nil {
		return SocialResult{}, err
	}
	if res.Error != "" {
		out := failed(res.Error, res.Description)
		out.Email = res.Email
		return out, nil
	}
	res.RedirectTo = st.CallbackURL
	if isNew && st.NewUserURL != "" {
		res.RedirectTo = st.NewUserURL
	}
	return res, nil
}

// takeState consumes the state row of a sign-in; errGone when it is unknown, expired or not readable.
func (s *Accounts) takeState(ctx context.Context, state string) (oauthState, error) {
	// A state is the identifier of its row, and the ones made here hold no colon: one that does names a row of another flow.
	if strings.Contains(state, ":") {
		return oauthState{}, errGone
	}
	var raw string
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		raw, err = takeVerification(ctx, tx, state)
		return err
	})
	if err != nil {
		return oauthState{}, err
	}
	var st oauthState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return oauthState{}, errGone
	}
	return st, nil
}

// signInWithProfile signs in the person a provider vouches for. A known account of the provider
// signs in; an email that already has an account is linked when the provider says it is verified;
// otherwise, for a sign-up (not a sign-in: that is refused as no_account), a new account is created, which needs a
// verified email and what sign-up allows.
func (s *Accounts) signInWithProfile(ctx context.Context, provider string, tok *oauth2.Token, prof socialProfile, intent Intent, client ClientInfo) (SocialResult, bool, error) {
	email := strings.ToLower(prof.Email)
	var res SocialResult
	var isNew bool
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		user, refusal, created, err := s.profileUser(ctx, tx, provider, tok, prof, intent, email)
		if err != nil {
			return err
		}
		if refusal != "" {
			res.Error = refusal
			switch refusal {
			case "signup_closed":
				res.Description = signupClosedMessage
			case "no_account":
				res.Description, res.Email = noAccountMessage, email
			}
			return nil
		}
		isNew = created
		res.Session, err = s.startSession(ctx, tx, user, false, client)
		return err
	})
	return res, isNew, err
}

// profileUser finds or creates the user of a provider profile; refusal is the error code when it may not sign in.
func (s *Accounts) profileUser(ctx context.Context, tx db.Unscoped, provider string, tok *oauth2.Token, prof socialProfile, intent Intent, email string) (user User, refusal string, created bool, err error) {
	acc, err := providerAccount(ctx, tx, provider, prof.ID)
	if err == nil {
		user, refusal, err = s.linkedUser(ctx, tx, provider, tok, prof, acc.UserID, email)
		return user, refusal, false, err
	}
	if !errors.Is(err, errGone) {
		return User{}, "", false, err
	}
	user, err = userByEmail(ctx, tx, email)
	switch {
	case err == nil:
		if !prof.EmailVerified {
			return User{}, "account_not_linked", false, nil
		}
		user, err = s.proveAndLink(ctx, tx, provider, tok, prof, user.ID)
		return user, "", false, err
	case errors.Is(err, errGone):
		if intent != IntentSignUp {
			return User{}, "no_account", false, nil
		}
		if !prof.EmailVerified {
			return User{}, "unable_to_create_user", false, nil
		}
		var refused string
		if user, refused, err = s.createVerifiedUser(ctx, tx, email, prof.Name, prof.Image); refused != "" || err != nil {
			return User{}, refused, false, err
		}
		created = true
	default:
		return User{}, "", false, err
	}
	if err := s.linkAccount(ctx, tx, provider, tok, prof, user.ID); err != nil {
		return User{}, "", false, err
	}
	return user, "", created, nil
}

// linkedUser is the user of a provider account that exists. A profile that vouches for the email of an account that is
// not verified proves the mailbox.
func (s *Accounts) linkedUser(ctx context.Context, tx db.Unscoped, provider string, tok *oauth2.Token, prof socialProfile, userID, email string) (User, string, error) {
	// The user is locked and the link read again: a proof of the mailbox that ran meanwhile may have removed it.
	user, err := lockUserRow(ctx, tx, userID)
	if err != nil {
		return User{}, "", err
	}
	if _, err := providerAccount(ctx, tx, provider, prof.ID); errors.Is(err, errGone) {
		return User{}, "account_not_linked", nil
	} else if err != nil {
		return User{}, "", err
	}
	if user.EmailVerified || !prof.EmailVerified || user.Email != email {
		return user, "", nil
	}
	user, err = s.proveAndLink(ctx, tx, provider, tok, prof, userID)
	return user, "", err
}

// proveAndLink verifies a user whose email the provider vouches for, dropping what an unverified account collected, and
// only then links the provider account, unless it is linked.
func (s *Accounts) proveAndLink(ctx context.Context, tx db.Unscoped, provider string, tok *oauth2.Token, prof socialProfile, userID string) (User, error) {
	user, err := promoteUnproven(ctx, tx, userID, s.now())
	if err != nil {
		return User{}, err
	}
	_, err = providerAccount(ctx, tx, provider, prof.ID)
	if errors.Is(err, errGone) {
		err = s.linkAccount(ctx, tx, provider, tok, prof, userID)
	}
	return user, err
}

func (s *Accounts) linkAccount(ctx context.Context, tx db.Unscoped, provider string, tok *oauth2.Token, prof socialProfile, userID string) error {
	id, err := NewID()
	if err != nil {
		return err
	}
	a := newAccount{ID: id, AccountID: prof.ID, ProviderID: provider, UserID: userID, Scope: &prof.Scope}
	if tok.AccessToken != "" {
		a.AccessToken = &tok.AccessToken
	}
	if tok.RefreshToken != "" {
		a.RefreshToken = &tok.RefreshToken
	}
	if !tok.Expiry.IsZero() {
		exp := tok.Expiry
		a.AccessTokenExpiresAt = &exp
	}
	if raw, ok := tok.Extra("id_token").(string); ok && raw != "" {
		a.IDToken = &raw
	}
	return createAccountRow(ctx, tx, a, s.now())
}
