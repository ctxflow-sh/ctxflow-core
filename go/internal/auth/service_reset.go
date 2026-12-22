package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// ResetChannel is how a password reset link reaches its user. Only a link that went to the mailbox of the account
// proves the email.
type ResetChannel string

// The channels a reset link can be issued through.
const (
	// ResetChannelEmail is a link mailed to the address of the account.
	ResetChannelEmail ResetChannel = "email"
	// ResetChannelOperator is a link an operator hands over (CLI, admin): it proves nothing about the mailbox.
	ResetChannelOperator ResetChannel = "operator"
)

const (
	resetTokenLifetime  = 30 * time.Minute
	verifyTokenLifetime = 24 * time.Hour
	resetMailTimeout    = 30 * time.Second
	resetIdentifier     = "reset-password:"
	verifyIdentifier    = "verify-email:"
)

// Refusals of IssueOperatorReset that the caller tells apart.
var (
	// ErrUserNotFound is a reset asked for an email that has no user.
	ErrUserNotFound = errors.New("auth: no user with that email")
	// ErrNoPassword is a reset asked for a user that has no password.
	ErrNoPassword = errors.New("auth: the user has no password")
)

// OperatorReset is a reset link an operator hands over.
type OperatorReset struct {
	Email     string
	Link      string
	ExpiresAt time.Time
}

var errResetToken = failure(400, "INVALID_TOKEN", "Invalid token")

// resetRecord is the value of a reset verification row.
type resetRecord struct {
	UserID  string       `json:"userId"`
	Channel ResetChannel `json:"channel"`
}

// ResetAvailable reports whether the reset by email is offered: password sign-in on and a mail transport set.
func (s *Accounts) ResetAvailable() bool {
	return s.cfg.Methods.Has(MethodPassword) && s.mailer.Configured()
}

// storeToken stores a single-use token as its hash under prefix and returns the token and when it expires.
func (s *Accounts) storeToken(ctx context.Context, prefix, value string, lifetime time.Duration) (string, time.Time, error) {
	token, err := randx.String(32, alphaToken)
	if err != nil {
		return "", time.Time{}, err
	}
	id, err := NewID()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires := now.Add(lifetime)
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, prefix+secretbox.SHA256Base64(token), value, expires, now)
	})
	return token, expires, err
}

// IssuePasswordReset stores a single-use reset token for a user that has a password and returns the link that opens
// the screen to set a new one. It does not send anything: the caller hands the link over through channel. It works
// without a mail transport. A user with no password is refused (errNoCredential).
func (s *Accounts) IssuePasswordReset(ctx context.Context, userID string, channel ResetChannel) (string, error) {
	link, _, err := s.issuePasswordReset(ctx, userID, channel)
	return link, err
}

// issuePasswordReset is IssuePasswordReset that also returns when the link expires.
func (s *Accounts) issuePasswordReset(ctx context.Context, userID string, channel ResetChannel) (string, time.Time, error) {
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		_, err := credentialOf(ctx, tx, userID)
		return err
	})
	if errors.Is(err, errGone) {
		return "", time.Time{}, errNoCredential
	}
	if err != nil {
		return "", time.Time{}, err
	}
	value, err := json.Marshal(resetRecord{UserID: userID, Channel: channel})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("encode reset: %w", err)
	}
	token, expires, err := s.storeToken(ctx, resetIdentifier, string(value), resetTokenLifetime)
	if err != nil {
		return "", time.Time{}, err
	}
	return s.cfg.BaseURL + "/reset-password?token=" + token, expires, nil
}

// ResetLink is a reset link an operator hands over and when it expires.
type ResetLink struct {
	URL       string
	ExpiresAt time.Time
}

// CreateResetLink issues a reset link for a user on behalf of an instance admin. Password sign-in off or an unknown
// user is a 404; a user with no password is a 409 (CREDENTIAL_ACCOUNT_NOT_FOUND). It does not end the sessions of the
// user and does not mark the email verified.
func (s *Accounts) CreateResetLink(ctx context.Context, userID string) (ResetLink, error) {
	if !s.cfg.Methods.Has(MethodPassword) {
		return ResetLink{}, apierr.NewNotFound("")
	}
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		_, err := userByID(ctx, tx, userID)
		return err
	})
	if errors.Is(err, errGone) {
		return ResetLink{}, apierr.NewNotFound("User not found")
	}
	if err != nil {
		return ResetLink{}, err
	}
	url, expires, err := s.issuePasswordReset(ctx, userID, ResetChannelOperator)
	if errors.Is(err, errNoCredential) {
		return ResetLink{}, apierr.New(apierr.NoLocalAccount, "")
	}
	if err != nil {
		return ResetLink{}, err
	}
	return ResetLink{URL: url, ExpiresAt: expires.UTC()}, nil
}

// IssueOperatorReset issues a reset link for the user with this email on behalf of an operator (the CLI). The link
// does not prove the mailbox. It returns ErrUserNotFound or ErrNoPassword when there is nothing to reset.
func (s *Accounts) IssueOperatorReset(ctx context.Context, email string) (OperatorReset, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var user User
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		user, err = userByEmail(ctx, tx, email)
		return err
	})
	if errors.Is(err, errGone) {
		return OperatorReset{}, ErrUserNotFound
	}
	if err != nil {
		return OperatorReset{}, err
	}
	issuedAt := s.now()
	link, err := s.IssuePasswordReset(ctx, user.ID, ResetChannelOperator)
	if errors.Is(err, errNoCredential) {
		return OperatorReset{}, ErrNoPassword
	}
	if err != nil {
		return OperatorReset{}, err
	}
	return OperatorReset{Email: user.Email, Link: link, ExpiresAt: issuedAt.Add(resetTokenLifetime).UTC()}, nil
}

// RequestPasswordReset mails a reset link when the email belongs to a user that has a password. It answers the
// same whether or not it did, so it does not tell which emails have an account.
func (s *Accounts) RequestPasswordReset(ctx context.Context, email string) error {
	if !s.ResetAvailable() {
		return failure(404, "", "Not found")
	}
	var user User
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		if user, err = userByEmail(ctx, tx, strings.ToLower(email)); err != nil {
			return err
		}
		_, err = credentialOf(ctx, tx, user.ID)
		return err
	})
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	link, err := s.IssuePasswordReset(ctx, user.ID, ResetChannelEmail)
	if err != nil {
		return err
	}
	// Sent after the answer: the time of the send would tell which emails have an account.
	msg := mail.Message{
		To:      user.Email,
		Subject: "Reset your ctxflow password",
		Text:    fmt.Sprintf("Reset your ctxflow password: %s\n\nThe link expires in 30 minutes and works once. If you did not ask for it, ignore this email.", link),
	}
	s.bg.Go(func() {
		sendCtx, cancel := s.bg.Detached(ctx, resetMailTimeout)
		defer cancel()
		if err := s.mailer.Send(sendCtx, msg); err != nil {
			s.log.Error("auth: could not send the password reset link", "error", err.Error())
		}
	})
	return nil
}

// ResetPasswordInput is the body of POST /reset-password.
type ResetPasswordInput struct {
	Token, NewPassword string
	Client             ClientInfo
}

// ResetPassword sets a new password with a reset token, ends every session of the user and starts a new one for this
// client. A token issued by email also proves the email. The token is consumed in the transaction that sets the
// password; a refused password leaves it usable.
func (s *Accounts) ResetPassword(ctx context.Context, in ResetPasswordInput) (NewSession, error) {
	if n := len([]rune(in.NewPassword)); n < PasswordMinLength || n > PasswordMaxLength {
		return NewSession{}, failure(400, "VALIDATION_ERROR", fmt.Sprintf("[body.newPassword] Password must have %d to %d characters", PasswordMinLength, PasswordMaxLength))
	}
	hash, err := HashPassword(in.NewPassword)
	if err != nil {
		return NewSession{}, err
	}
	var out NewSession
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		out, err = s.applyReset(ctx, tx, in, hash)
		return err
	})
	if errors.Is(err, errGone) {
		return NewSession{}, errResetToken
	}
	return out, err
}

// sendVerificationMail stores a 24 h token for user and mails the link that confirms the email.
func (s *Accounts) sendVerificationMail(ctx context.Context, user User) error {
	token, _, err := s.storeToken(ctx, verifyIdentifier, user.ID, verifyTokenLifetime)
	if err != nil {
		return err
	}
	link := s.cfg.BaseURL + "/api/auth/verify-email?token=" + token
	err = s.mailer.Send(ctx, mail.Message{
		To:      user.Email,
		Subject: "Confirm your email for ctxflow",
		Text:    fmt.Sprintf("Confirm your email for ctxflow: %s\n\nThe link expires in 24 hours and works once. If you did not ask for it, ignore this email.", link),
	})
	if err != nil {
		s.log.Error("auth: could not send the verification link", "error", err.Error())
		return errMailDelivery("confirmation")
	}
	return nil
}

// SendVerificationEmail mails a new confirmation link to an unverified user. It answers 404 without a mail transport
// and does nothing for a user that is verified already.
func (s *Accounts) SendVerificationEmail(ctx context.Context, user User) error {
	if !s.mailer.Configured() {
		return failure(404, "", "Not found")
	}
	if user.EmailVerified {
		return nil
	}
	return s.sendVerificationMail(ctx, user)
}

// VerifyEmail consumes a confirmation token and marks its user verified; false when the token is unknown, used or expired.
func (s *Accounts) VerifyEmail(ctx context.Context, token string) (bool, error) {
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		userID, err := takeVerification(ctx, tx, verifyIdentifier+secretbox.SHA256Base64(token))
		if err != nil {
			return err
		}
		if _, err := userByID(ctx, tx, userID); err != nil {
			return err
		}
		return markVerified(ctx, tx, userID, s.now())
	})
	if errors.Is(err, errGone) {
		return false, nil
	}
	return err == nil, err
}

// applyReset consumes the token and sets the password inside one transaction, and starts the session of the user.
func (s *Accounts) applyReset(ctx context.Context, tx db.Unscoped, in ResetPasswordInput, hash string) (NewSession, error) {
	raw, err := takeVerification(ctx, tx, resetIdentifier+secretbox.SHA256Base64(in.Token))
	if err != nil {
		return NewSession{}, err
	}
	var rec resetRecord
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return NewSession{}, errGone
	}
	user, err := userByID(ctx, tx, rec.UserID)
	if err != nil {
		return NewSession{}, err
	}
	cred, err := credentialOf(ctx, tx, user.ID)
	if err != nil {
		return NewSession{}, err
	}
	if rec.Channel == ResetChannelEmail && !user.EmailVerified {
		err = s.replaceUnproven(ctx, tx, user.ID, hash)
		user.EmailVerified = true
	} else {
		err = s.replacePassword(ctx, tx, user.ID, cred.ID, hash)
	}
	if err != nil {
		return NewSession{}, err
	}
	return s.startSession(ctx, tx, user, false, in.Client)
}

// replacePassword sets the password of a credential account and ends every session of the user.
func (s *Accounts) replacePassword(ctx context.Context, tx db.Unscoped, userID, accountID, hash string) error {
	if err := dropUserSessions(ctx, tx, userID); err != nil {
		return err
	}
	return setPassword(ctx, tx, accountID, hash, s.now())
}

// replaceUnproven marks an unverified user as verified, drops what the unproven account collected (the mailbox is now
// proven) and gives it a credential account with the new password.
func (s *Accounts) replaceUnproven(ctx context.Context, tx db.Unscoped, userID, hash string) error {
	now := s.now()
	if err := promoteUnproven(ctx, tx, userID, now); err != nil {
		return err
	}
	id, err := NewID()
	if err != nil {
		return err
	}
	return createAccountRow(ctx, tx, newAccount{ID: id, AccountID: userID, ProviderID: "credential", UserID: userID, Password: &hash}, now)
}
