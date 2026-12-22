package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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
