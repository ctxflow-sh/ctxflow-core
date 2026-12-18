package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
)

// DeleteRequest asks to delete the account of user: it stores a 24 h token and mails the link.
func (s *Accounts) DeleteRequest(ctx context.Context, user User, callbackURL string) error {
	if !s.mailer.Configured() {
		return errDeleteNoMail
	}
	// No link is mailed that could not be used. The callback reads the token and prepares the organizations, then
	// consumes the token and drops the user in one transaction: a refusal leaves the token valid, and a failed drop
	// does not burn it (see DeleteWithToken).
	if s.deleter == nil {
		return errDeleteUnavailable
	}
	if err := s.assertDeletable(ctx, user.ID); err != nil {
		return err
	}
	token, err := randx.String(32, alphaToken)
	if err != nil {
		return err
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	now := s.now()
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, "delete-account-"+token, user.ID, now.Add(deleteTokenLifetime), now)
	})
	if err != nil {
		return err
	}
	if callbackURL == "" {
		callbackURL = "/"
	}
	link := fmt.Sprintf("%s/api/auth/delete-user/callback?token=%s&callbackURL=%s", s.cfg.BaseURL, token, url.QueryEscape(callbackURL))
	err = s.mailer.Send(ctx, mail.Message{
		To:      user.Email,
		Subject: "Confirm the deletion of your ctxflow account",
		Text: fmt.Sprintf("Confirm the deletion of your ctxflow account: %s\n\nOpen the link while you are signed in. Your login is deleted at once, "+
			"and organizations where you are the only member are deleted with it. The link expires in 24 hours. If you did not ask for it, ignore this email.", link),
	})
	if err != nil {
		s.log.Error("auth: could not send the delete-account link", "error", err.Error())
		return errMailDelivery("confirmation")
	}
	return nil
}

var errDeleteUnavailable = failure(501, "", "Deleting an account is not available yet on this server.")

var errDeleteNoMail = failure(501, "", "Deleting an account needs email to confirm it, and this instance has no mail configured.")

// assertDeletable refuses when the user is the only owner of an organization that has other members.
func (s *Accounts) assertDeletable(ctx context.Context, userID string) error {
	var orgs []ownedOrganization
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		orgs, err = organizationsOf(ctx, tx, userID)
		return err
	})
	if err != nil {
		return err
	}
	var blocking []string
	for _, o := range orgs {
		if o.Members > 1 && o.IsOwner && o.Owner == 1 {
			blocking = append(blocking, fmt.Sprintf("%s (%d members)", o.Name, o.Members))
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	return failure(409, "", fmt.Sprintf("You are the only owner of %s. Transfer the owner role or delete the organization first.", strings.Join(blocking, ", ")))
}

// DeleteTokenOwnedBy refuses a delete link that was issued to another user, and leaves the token.
func (s *Accounts) DeleteTokenOwnedBy(ctx context.Context, userID, token string) error {
	var owner string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		owner, err = verificationValue(ctx, tx, "delete-account-"+token)
		return err
	})
	if errors.Is(err, errGone) || (err == nil && owner == userID) {
		return nil
	}
	if err != nil {
		return err
	}
	return errInvalidToken
}

// DeleteWithToken deletes the account of user when the token was issued to them. The token is read first, without
// consuming it, and the organizations are prepared; the token is consumed in the same transaction that drops the user
// and their sessions. So a refusal of the preparation (the only owner of an organization with members) leaves the link
// usable, and a failure of the delete rolls the consumption back with it.
func (s *Accounts) DeleteWithToken(ctx context.Context, user User, token string) error {
	if s.deleter == nil {
		return failure(501, "", "Deleting an account by link is not available yet.")
	}
	identifier := "delete-account-" + token
	var owner string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		owner, err = verificationValue(ctx, tx, identifier)
		return err
	})
	if errors.Is(err, errGone) || (err == nil && owner != user.ID) {
		return errInvalidToken
	}
	if err != nil {
		return err
	}
	if err := s.deleter.PrepareAccountDelete(ctx, user.ID); err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		owner, err := takeVerification(ctx, tx, identifier)
		if errors.Is(err, errGone) || (err == nil && owner != user.ID) {
			return errInvalidToken // used meanwhile, or expired
		}
		if err != nil {
			return err
		}
		if err := dropUser(ctx, tx, user.ID); err != nil {
			return err
		}
		return dropUserSessions(ctx, tx, user.ID)
	})
}
