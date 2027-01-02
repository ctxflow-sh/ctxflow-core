package auth

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"golang.org/x/oauth2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The refusals of a sign-in with the identity provider of an organization. Nothing is written when one is returned.
var (
	// ErrEmailNotCovered is an email that the organization does not own.
	ErrEmailNotCovered = errors.New("auth: the organization does not own the email")
	// ErrMembershipRefused is an organization that cannot take the member; Enroll wraps the reason in it.
	ErrMembershipRefused = errors.New("auth: the organization cannot take the member")
)

// maxNameLength is the longest name a user may have, in characters.
const maxNameLength = 100

// FederatedSignIn is a person that the identity provider of an organization vouched for.
type FederatedSignIn struct {
	// ProviderID and Subject are the identity: the provider id of the organization and the id of the person there.
	ProviderID, Subject string
	// Email is in lower case.
	Email, Name    string
	OrganizationID string
	// Covers reports whether the organization owns an email: nobody is signed in, linked or created with another one.
	Covers func(ctx context.Context, tx db.Unscoped, email string) (bool, error)
	// Enroll makes the user a member of the organization when it is not one.
	Enroll func(ctx context.Context, tx db.Unscoped, userID string) error
	Client ClientInfo
}

// SignInFederated signs the person in, with the organization as the active one of the session. The account is the one
// of the identity; without one, the account of the email, which is linked (an unverified one loses its other access
// first); without one, a new account with a verified email, also when sign-up is closed: the provider is the
// organization's.
func (s *Accounts) SignInFederated(ctx context.Context, in FederatedSignIn) (NewSession, error) {
	var out NewSession
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := holdSignInEmail(ctx, tx, in.Email); err != nil {
			return err
		}
		covered, err := in.Covers(ctx, tx, in.Email)
		if err == nil && !covered {
			err = ErrEmailNotCovered
		}
		if err != nil {
			return err
		}
		user, err := s.federatedUser(ctx, tx, in)
		if err != nil {
			return err
		}
		if err := in.Enroll(ctx, tx, user.ID); err != nil {
			return err
		}
		out, err = s.startSessionIn(ctx, tx, user, false, in.Client, &in.OrganizationID)
		return err
	})
	if err != nil {
		return NewSession{}, err
	}
	return out, nil
}

// federatedUser finds or creates the user of the identity and links it.
func (s *Accounts) federatedUser(ctx context.Context, tx db.Unscoped, in FederatedSignIn) (User, error) {
	acc, err := providerAccount(ctx, tx, in.ProviderID, in.Subject)
	switch {
	case err == nil:
		return s.linkedFederatedUser(ctx, tx, in, acc.UserID)
	case !errors.Is(err, errGone):
		return User{}, err
	}
	user, err := userByEmail(ctx, tx, in.Email)
	switch {
	case err == nil:
		return s.proveAndLinkFederated(ctx, tx, in, user.ID)
	case !errors.Is(err, errGone):
		return User{}, err
	}
	return s.createFederatedUser(ctx, tx, in)
}

// linkedFederatedUser is the user of a known identity. Its stored email stays as it is.
func (s *Accounts) linkedFederatedUser(ctx context.Context, tx db.Unscoped, in FederatedSignIn, userID string) (User, error) {
	user, err := lockUserRow(ctx, tx, userID)
	if err != nil || user.EmailVerified || user.Email != in.Email {
		return user, err
	}
	return s.proveAndLinkFederated(ctx, tx, in, userID)
}

// proveAndLinkFederated is proveAndLink for the identity. No token of the provider is kept.
func (s *Accounts) proveAndLinkFederated(ctx context.Context, tx db.Unscoped, in FederatedSignIn, userID string) (User, error) {
	return s.proveAndLink(ctx, tx, in.ProviderID, &oauth2.Token{}, socialProfile{ID: in.Subject}, userID)
}

func (s *Accounts) createFederatedUser(ctx context.Context, tx db.Unscoped, in FederatedSignIn) (User, error) {
	id, err := NewID()
	if err != nil {
		return User{}, err
	}
	user, err := createUserRow(ctx, tx, newUser{ID: id, Name: federatedName(in.Name, in.Email), Email: in.Email, EmailVerified: true}, s.now())
	if err != nil {
		return User{}, err
	}
	return user, s.linkAccount(ctx, tx, in.ProviderID, &oauth2.Token{}, socialProfile{ID: in.Subject}, user.ID)
}

// federatedName is the name of the provider without control characters, or the local part of the email.
func federatedName(name, email string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name))
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	runes := []rune(name)
	return string(runes[:min(len(runes), maxNameLength)])
}
