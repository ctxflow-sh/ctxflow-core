package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
)

// Entry is the route by which a password sign-up arrives.
type Entry int

// The entry points.
const (
	EntrySetup Entry = iota
	EntryJoin
)

// NewAccountInput is the body of setup and join.
type NewAccountInput struct {
	Name, Email, Password string
	InvitationID          string
	Entry                 Entry
	Client                ClientInfo
}

// SignUp creates the account of the first admin or of an invitation holder and signs it in. The first admin is
// verified; an invitation holder is too unless a mail transport is set, which then mails the confirmation link.
// Setup says why it refuses; join answers the one `signup_closed` for every refusal. The rule is
// asked before any hashing, so a refusal costs no work and never tells whether the email has an account.
func (s *Accounts) SignUp(ctx context.Context, in NewAccountInput) (NewSession, error) {
	email := strings.ToLower(in.Email)
	if in.Entry == EntrySetup {
		if err := s.assertSetup(ctx, email); err != nil {
			return NewSession{}, err
		}
	} else if ok, err := s.passwordSignupAllowed(ctx, email, in.InvitationID); err != nil || !ok {
		return NewSession{}, orClosed(err)
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return NewSession{}, err
	}
	refused := errSignupClosed()
	if in.Entry == EntrySetup {
		refused = errAlreadySetUp()
	}
	var out NewSession
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := s.lockedSetupCheck(ctx, tx, in.Entry, email); err != nil {
			return err
		}
		var err error
		out, err = s.createPasswordAccount(ctx, tx, in, email, hash)
		return err
	})
	if errors.Is(err, errEmailTaken) || errors.Is(err, errSignupRefused) {
		return NewSession{}, refused
	}
	if err == nil && !out.User.EmailVerified {
		// The account is created and signed in: a mail that fails is told by the banner, whose Resend sends it again.
		if mailErr := s.sendVerificationMail(ctx, out.User); mailErr != nil {
			s.log.Error("auth: could not send the confirmation after sign-up", "error", mailErr.Error())
		}
	}
	return out, err
}

// lockedSetupCheck makes two setups at once safe: the second waits for the first, then sees a used instance and refuses.
func (s *Accounts) lockedSetupCheck(ctx context.Context, tx db.Unscoped, entry Entry, email string) error {
	if entry != EntrySetup {
		return nil
	}
	if err := lockSetup(ctx, tx); err != nil {
		return err
	}
	return s.setupRefusal(ctx, tx, email)
}

var errSignupRefused = errors.New("auth: sign-up refused")

// The refusals of setup and join, with the data of their codes.
func errSignupClosed() *apierr.Error {
	return apierr.Of(apierr.SignupClosed, "", apierr.SignupClosedData{Code: "signup_closed"})
}

func errAlreadySetUp() *apierr.Error {
	return apierr.Of(apierr.AlreadySetUp, "", apierr.AlreadySetUpData{Code: "already_set_up"})
}

func errNotInstanceAdmin() *apierr.Error {
	return apierr.Of(apierr.NotInstanceAdmin, "", apierr.NotInstanceAdminData{Code: "not_instance_admin"})
}

func orClosed(err error) error {
	if err != nil {
		return err
	}
	return errSignupClosed()
}

// createPasswordAccount re-asks the sign-up rule inside the transaction (the user-create hook) and inserts the user, its credential account and a session.
func (s *Accounts) createPasswordAccount(ctx context.Context, tx db.Unscoped, in NewAccountInput, email, hash string) (NewSession, error) {
	ok, err := s.passwordSignupAllowedIn(ctx, tx, email, in.InvitationID)
	if err != nil {
		return NewSession{}, err
	}
	if !ok {
		return NewSession{}, errSignupRefused
	}
	id, err := NewID()
	if err != nil {
		return NewSession{}, err
	}
	now := s.now()
	// An invitation does not prove the mailbox: with mail configured the account waits for its confirmation link.
	verified := in.Entry != EntryJoin || !s.mailer.Configured()
	user, err := createUserRow(ctx, tx, newUser{ID: id, Name: in.Name, Email: email, EmailVerified: verified}, now)
	if err != nil {
		return NewSession{}, err
	}
	accountID, err := NewID()
	if err != nil {
		return NewSession{}, err
	}
	if err := createAccountRow(ctx, tx, newAccount{ID: accountID, AccountID: user.ID, ProviderID: "credential", UserID: user.ID, Password: &hash}, now); err != nil {
		return NewSession{}, err
	}
	return s.startSession(ctx, tx, user, false, in.Client)
}

func (s *Accounts) assertSetup(ctx context.Context, email string) error {
	return s.read(ctx, func(ctx context.Context, tx db.Unscoped) error { return s.setupRefusal(ctx, tx, email) })
}

// setupRefusal is the error that setup answers for email, or nil when the first admin may be created.
func (s *Accounts) setupRefusal(ctx context.Context, tx db.Unscoped, email string) error {
	passwordOn := s.cfg.Methods.Has(MethodPassword)
	var none bool
	if passwordOn {
		var err error
		if none, err = noUsers(ctx, tx); err != nil {
			return err
		}
	}
	switch SetupRefusalOf(passwordOn, none, s.isAdmin(email, true)) {
	case SetupPasswordOff:
		return errSignupClosed()
	case SetupAlreadyDone:
		return errAlreadySetUp()
	case SetupNotListed:
		return errNotInstanceAdmin()
	case SetupAllowed:
		// Nothing refuses the setup.
	}
	return nil
}

func (s *Accounts) passwordSignupAllowed(ctx context.Context, email, invitationID string) (bool, error) {
	var ok bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		ok, err = s.passwordSignupAllowedIn(ctx, tx, email, invitationID)
		return err
	})
	return ok, err
}

func (s *Accounts) passwordSignupAllowedIn(ctx context.Context, tx db.Unscoped, email, invitationID string) (bool, error) {
	if !s.cfg.Methods.Has(MethodPassword) {
		return false, nil
	}
	listed := s.isAdmin(email, true)
	var none bool
	if listed {
		var err error
		if none, err = noUsers(ctx, tx); err != nil {
			return false, err
		}
	}
	var matches, byAdmin bool
	if invitationID != "" {
		who, err := pendingInviter(ctx, tx, email, invitationID)
		switch {
		case errors.Is(err, errGone):
		case err != nil:
			return false, err
		default:
			matches, byAdmin = true, s.isAdmin(who.Email, who.Verified)
		}
	}
	return PasswordSignupAllowed(true, none, listed, matches, byAdmin), nil
}

// PasswordSignupAvailable reports whether /register creates accounts with a password: password sign-in on, sign-up
// open and a mail transport set (the account must confirm its email).
func (s *Accounts) PasswordSignupAvailable() bool {
	return s.cfg.Methods.Has(MethodPassword) && s.cfg.Signup == SignupOpen && s.mailer.Configured()
}

// RegisterInput is the body of POST /sign-up.
type RegisterInput struct{ Name, Email, Password string }

// Register creates an unverified account with a password and mails the link that confirms the email; it does not sign
// in. For an email that has an account it changes nothing and mails a notice. It answers the same in both cases: the
// hash and the user write are done before the answer, the token write and the mail after it. While the instance has no
// user it answers 404: the first account is made at /setup.
func (s *Accounts) Register(ctx context.Context, in RegisterInput) error {
	if !s.PasswordSignupAvailable() {
		return failure(404, "", "Not found")
	}
	if f := checkPasswordLength(in.Password); f != nil {
		return f
	}
	first, err := s.noUsers(ctx)
	if err != nil {
		return err
	}
	if first {
		return failure(404, "", "Not found")
	}
	email := strings.ToLower(in.Email)
	hash, err := HashPassword(in.Password)
	if err != nil {
		return err
	}
	created, err := s.insertPasswordUser(ctx, in.Name, email, hash)
	taken := errors.Is(err, errEmailTaken)
	if err != nil && !taken {
		return err
	}
	s.bg.Go(func() {
		sendCtx, cancel := s.bg.Detached(ctx, resetMailTimeout)
		defer cancel()
		if taken {
			s.mailAlreadyRegistered(sendCtx, email)
		} else if err := s.sendVerificationMail(sendCtx, created); err != nil {
			s.log.Error("auth: could not send the confirmation after sign-up", "error", err.Error())
		}
	})
	return nil
}

// insertPasswordUser inserts an unverified user and its credential account; errEmailTaken when the email has an account.
func (s *Accounts) insertPasswordUser(ctx context.Context, name, email, hash string) (User, error) {
	var created User
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		id, err := NewID()
		if err != nil {
			return err
		}
		if created, err = createUserRow(ctx, tx, newUser{ID: id, Name: name, Email: email}, s.now()); err != nil {
			return err
		}
		accountID, err := NewID()
		if err != nil {
			return err
		}
		return createAccountRow(ctx, tx, newAccount{ID: accountID, AccountID: created.ID, ProviderID: "credential", UserID: created.ID, Password: &hash}, s.now())
	})
	return created, err
}

// mailAlreadyRegistered tells an email that tried to sign up that it has an account, and where to sign in.
func (s *Accounts) mailAlreadyRegistered(ctx context.Context, email string) {
	err := s.mailer.Send(ctx, mail.Message{
		To:      email,
		Subject: "You already have a ctxflow account",
		Text:    fmt.Sprintf("Someone asked to create a ctxflow account with this email, but it has one already. Sign in: %s/login\n\nIf it was not you, ignore this email.", s.cfg.BaseURL),
	})
	if err != nil {
		s.log.Error("auth: could not send the already-registered notice", "error", err.Error())
	}
}

// noUsers reports whether the instance has no user yet.
func (s *Accounts) noUsers(ctx context.Context) (bool, error) {
	var none bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		none, err = noUsers(ctx, tx)
		return err
	})
	return none, err
}
