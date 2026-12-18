package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// MagicLinkInput is the body of POST /sign-in/magic-link.
type MagicLinkInput struct {
	Email, Name                               string
	CallbackURL, NewUserCallbackURL, ErrorURL string
}

// magicRecord is the value of a magic-link verification row.
type magicRecord struct {
	Type  string `json:"type"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

var (
	errMailDelivery = func(what string) *Failure {
		return failure(500, "", "We could not send the "+what+" email. Try again later.")
	}
)

// RequestMagicLink stores a single-use token (as its hash) and mails the link.
func (s *Accounts) RequestMagicLink(ctx context.Context, in MagicLinkInput) error {
	if !s.cfg.Methods.Has(MethodMagicLink) {
		return failure(404, "", "Sign-in by email link is not enabled.")
	}
	token, err := randx.String(32, alphaMagic)
	if err != nil {
		return err
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	value, err := json.Marshal(magicRecord{Type: "magic-link", Email: in.Email, Name: in.Name})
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
	err = s.mailer.Send(ctx, mail.Message{
		To:      in.Email,
		Subject: "Your ctxflow sign-in link",
		Text:    fmt.Sprintf("Sign in to ctxflow: %s\n\nThe link expires in 5 minutes and works once. If you did not ask for it, ignore this email.", link),
	})
	if err != nil {
		s.log.Error("auth: could not send the magic link", "error", err.Error())
		return errMailDelivery("sign-in")
	}
	return nil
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

const signupClosedMessage = "Sign-up is closed on this instance."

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
