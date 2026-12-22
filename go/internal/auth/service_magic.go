package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// Intent is what a sign-in with a link or a provider is for: signing in to an account, or creating one.
type Intent string

// The intents. An empty intent is IntentSignIn.
const (
	IntentSignIn Intent = "signin"
	IntentSignUp Intent = "signup"
)

// ValidIntent reports whether v is an intent or empty (the default, IntentSignIn).
func ValidIntent(v string) bool {
	return v == "" || Intent(v) == IntentSignIn || Intent(v) == IntentSignUp
}

// MagicLinkInput is the body of POST /sign-in/magic-link.
type MagicLinkInput struct {
	Email, Name                               string
	CallbackURL, NewUserCallbackURL, ErrorURL string
	Intent                                    Intent
}

// magicRecord is the value of a magic-link verification row.
type magicRecord struct {
	Type  string `json:"type"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
	// Intent is what the link was asked for; a link of IntentSignIn never creates an account.
	Intent Intent `json:"intent,omitempty"`
}

var errMailDelivery = func(what string) *FailureError {
	return failure(500, "", "We could not send the "+what+" email. Try again later.")
}

// RequestMagicLink stores a single-use token (as its hash) and mails the link after the answer, so that the answer does
// not wait for the mail. To sign in with an email that has no account it mails a notice that points to /register
// instead, and stores no token (one insert less before the answer). The answer is the same either way. A mail that
// fails is logged.
func (s *Accounts) RequestMagicLink(ctx context.Context, in MagicLinkInput) error {
	if !s.cfg.Methods.Has(MethodMagicLink) {
		return failure(404, "", "Sign-in by email link is not enabled.")
	}
	if in.Intent != IntentSignUp {
		known, err := s.hasAccount(ctx, in.Email)
		if err != nil {
			return err
		}
		if !known {
			s.sendInBackground(ctx, "no-account notice", s.noAccountMessage(in.Email))
			return nil
		}
	}
	token, err := randx.String(32, alphaMagic)
	if err != nil {
		return err
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	value, err := json.Marshal(magicRecord{Type: "magic-link", Email: in.Email, Name: in.Name, Intent: in.Intent})
	if err != nil {
		return fmt.Errorf("encode magic link: %w", err)
	}
	now := s.now()
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, "magic-link:"+secretbox.SHA256Base64(token), string(value), now.Add(magicLinkLifetime), now)
	})
	if err != nil {
		return err
	}
	callback := in.CallbackURL
	if callback == "" {
		callback = "/"
	}
	pairs := []string{"token", token, "callbackURL", callback}
	if in.NewUserCallbackURL != "" {
		pairs = append(pairs, "newUserCallbackURL", in.NewUserCallbackURL)
	}
	if in.ErrorURL != "" {
		pairs = append(pairs, "errorCallbackURL", in.ErrorURL)
	}
	link := s.cfg.BaseURL + "/api/auth/magic-link/verify?" + encodeQuery(pairs)
	s.sendInBackground(ctx, "magic link", mail.Message{
		To:      in.Email,
		Subject: "Your ctxflow sign-in link",
		Text:    fmt.Sprintf("Sign in to ctxflow: %s\n\nThe link expires in 5 minutes and works once. If you did not ask for it, ignore this email.", link),
	})
	return nil
}

// sendInBackground sends msg after the answer; a failure is logged (what names the mail in the log).
func (s *Accounts) sendInBackground(ctx context.Context, what string, msg mail.Message) {
	s.inBackground(ctx, what, func(ctx context.Context) error { return s.mailer.Send(ctx, msg) })
}

// inBackground runs task after the answer, on a context that outlives the request; a failure is logged (what names
// the task in the log).
func (s *Accounts) inBackground(ctx context.Context, what string, task func(context.Context) error) {
	s.bg.Go(func() {
		taskCtx, cancel := s.bg.Detached(ctx, resetMailTimeout)
		defer cancel()
		if err := task(taskCtx); err != nil {
			s.log.Error("auth: could not send the "+what, "error", err.Error())
		}
	})
}

// hasAccount reports whether an account exists for email.
func (s *Accounts) hasAccount(ctx context.Context, email string) (bool, error) {
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		_, err := userByEmail(ctx, tx, strings.ToLower(email))
		return err
	})
	if errors.Is(err, errGone) {
		return false, nil
	}
	return err == nil, err
}

// noAccountMessage is the mail that tells an email that tried to sign in that it has no account, and where to create one.
func (s *Accounts) noAccountMessage(email string) mail.Message {
	link := s.cfg.BaseURL + "/register?email=" + url.QueryEscape(email)
	return mail.Message{
		To:      email,
		Subject: "No ctxflow account for this email",
		Text:    fmt.Sprintf("Someone asked to sign in to ctxflow with this email, but it has no account. Create one: %s\n\nIf it was not you, ignore this email.", link),
	}
}

// MagicLinkResult is the outcome of opening a magic link: a session, or the error the browser is sent back with.
type MagicLinkResult struct {
	Session NewSession
	// IsNew is true when the link created the account.
	IsNew bool
	// Error and Description are set when the link did not sign in.
	Error, Description string
}

// VerifyMagicLink consumes a magic-link token and signs its email in, creating the account when
// sign-up allows it.
func (s *Accounts) VerifyMagicLink(ctx context.Context, token string, client ClientInfo) (MagicLinkResult, error) {
	if !s.cfg.Methods.Has(MethodMagicLink) {
		return MagicLinkResult{}, failure(404, "", "Sign-in by email link is not enabled.")
	}
	identifier := "magic-link:" + secretbox.SHA256Base64(token)
	var raw string
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		raw, err = takeVerification(ctx, tx, identifier)
		return err
	})
	if errors.Is(err, errGone) {
		return MagicLinkResult{Error: "INVALID_TOKEN"}, nil
	}
	if err != nil {
		return MagicLinkResult{}, err
	}
	var rec magicRecord
	if json.Unmarshal([]byte(raw), &rec) != nil || rec.Type != "magic-link" || !ValidEmail(rec.Email) {
		return MagicLinkResult{Error: "INVALID_TOKEN"}, nil
	}
	return s.signInVerifiedEmail(ctx, rec, client)
}

func (s *Accounts) signInVerifiedEmail(ctx context.Context, rec magicRecord, client ClientInfo) (MagicLinkResult, error) {
	email := strings.ToLower(rec.Email)
	var res MagicLinkResult
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		user, err := userByEmail(ctx, tx, email)
		if errors.Is(err, errGone) && rec.Intent != IntentSignUp {
			res.Error, res.Description = "no_account", noAccountMessage
			return nil
		}
		if errors.Is(err, errGone) {
			var refused string
			if user, refused, err = s.createVerifiedUser(ctx, tx, email, rec.Name, ""); refused != "" {
				res.Error, res.Description = refused, signupClosedMessage
				return nil
			}
			res.IsNew = true
		}
		if err != nil {
			return err
		}
		if !user.EmailVerified {
			// The link proves the mailbox: nothing that the unverified account collected stays (revokeUnprovenAccountAccess).
			if err := promoteUnproven(ctx, tx, user.ID, s.now()); err != nil {
				return err
			}
			user.EmailVerified = true
		}
		res.Session, err = s.startSession(ctx, tx, user, false, client)
		return err
	})
	return res, err
}

const (
	signupClosedMessage = "Sign-up is closed on this instance."
	noAccountMessage    = "No account for this email."
)

// createVerifiedUser makes the account of an email that was proven (a magic link or a provider that
// vouches for it). With sign-up closed it needs an invitation, an instance admin or an empty
// instance; the second return value is then "signup_closed".
func (s *Accounts) createVerifiedUser(ctx context.Context, tx db.Unscoped, email, name, image string) (User, string, error) {
	invited, err := s.hasInvitation(ctx, tx, email)
	if err != nil {
		return User{}, "", err
	}
	none, err := noUsers(ctx, tx)
	if err != nil {
		return User{}, "", err
	}
	// With password sign-in on, the first account of an empty instance is created at /setup, by its admin, and by nothing else.
	if none && s.cfg.Methods.Has(MethodPassword) {
		return User{}, "signup_closed", nil
	}
	if !SignupAllowed(s.cfg.Signup, s.isAdmin(email, true), invited, none) {
		return User{}, "signup_closed", nil
	}
	id, err := NewID()
	if err != nil {
		return User{}, "", err
	}
	var img *string
	if image != "" {
		img = &image
	}
	user, err := createUserRow(ctx, tx, newUser{ID: id, Name: name, Email: email, EmailVerified: true, Image: img}, s.now())
	return user, "", err
}

func (s *Accounts) hasInvitation(ctx context.Context, tx db.Unscoped, email string) (bool, error) {
	_, err := pendingInviter(ctx, tx, strings.ToLower(email), "")
	if errors.Is(err, errGone) {
		return false, nil
	}
	return err == nil, err
}
