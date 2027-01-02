package auth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Mailer sends the emails of the account flows.
type Mailer interface {
	// Configured reports whether a transport is set.
	Configured() bool
	// Send delivers a message.
	Send(ctx context.Context, msg mail.Message) error
}

// AccountDeleter removes what an account delete takes with it besides the user: the organizations
// the user is alone in. It lives in the purge module; it runs before the user row goes.
type AccountDeleter interface {
	// PrepareAccountDelete checks the sole-owner rule again under lock and marks the organizations deleted.
	PrepareAccountDelete(ctx context.Context, userID string) error
}

// AccountsConfig is how the account flows are set up.
type AccountsConfig struct {
	// BaseURL is the public URL of the app (CTXFLOW_BASE_URL).
	BaseURL string
	Methods Methods
	Signup  SignupMode
	// Admins are the instance administrators' emails (lower case).
	Admins map[string]bool
	// Social lists the configured OAuth sign-in providers.
	Social map[string]OAuthCredentials
}

// OAuthCredentials are the client id and secret of a social provider.
type OAuthCredentials struct {
	ClientID, ClientSecret string
}

// Accounts is the use cases of the /api/auth surface: sign in and out, magic link, password
// change, account delete and the creation of accounts.
type Accounts struct {
	pool    *db.Pool
	cfg     AccountsConfig
	mailer  Mailer
	deleter AccountDeleter
	bg      *background.Group
	log     *slog.Logger
	now     func() time.Time
	// sso reports whether some organization can sign in with its identity provider; set with SetSSO.
	sso func(context.Context) (bool, error)
}

// SetSSO sets what tells whether single sign-on is offered on the instance.
func (s *Accounts) SetSSO(available func(context.Context) (bool, error)) { s.sso = available }

// NewAccounts returns the account use cases; bg tracks the mails that are sent after the answer. deleter may be nil: the account delete by link is then
// answered 501.
func NewAccounts(pool *db.Pool, cfg AccountsConfig, mailer Mailer, deleter AccountDeleter, bg *background.Group, log *slog.Logger) *Accounts {
	return &Accounts{pool: pool, cfg: cfg, mailer: mailer, deleter: deleter, bg: bg, log: log, now: time.Now}
}

// NewSession is a session that was just created.
type NewSession struct {
	Token                string
	ExpiresAt            time.Time
	DontRemember         bool
	User                 User
	ActiveOrganizationID string
}

// ClientInfo is what a session records about the request that made it.
type ClientInfo struct {
	IP, UserAgent string
}

func (c ClientInfo) ptrs() (*string, *string) {
	return ptrx.NilIfZero(c.IP), ptrx.NilIfZero(c.UserAgent)
}

func (s *Accounts) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.Snapshot, fn)
}

func (s *Accounts) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}

func (s *Accounts) isAdmin(email string, verified bool) bool {
	return verified && s.cfg.Admins[strings.ToLower(email)]
}

// startSession inserts a session of user; the user starts in their oldest live organization.
func (s *Accounts) startSession(ctx context.Context, tx db.Unscoped, user User, dontRemember bool, client ClientInfo) (NewSession, error) {
	return s.startSessionIn(ctx, tx, user, dontRemember, client, nil)
}

// startSessionIn is startSession that starts in organizationID, when there is one.
func (s *Accounts) startSessionIn(ctx context.Context, tx db.Unscoped, user User, dontRemember bool, client ClientInfo, organizationID *string) (NewSession, error) {
	id, err := NewID()
	if err != nil {
		return NewSession{}, err
	}
	token, err := NewID()
	if err != nil {
		return NewSession{}, err
	}
	now := s.now()
	life := SessionLifetime
	if dontRemember {
		life = shortSessionLifetime
	}
	ip, ua := client.ptrs()
	org, err := createSessionRow(ctx, tx, newSession{ID: id, Token: token, UserID: user.ID, ExpiresAt: now.Add(life), IPAddress: ip, UserAgent: ua, OrganizationID: organizationID}, now)
	if err != nil {
		return NewSession{}, err
	}
	return NewSession{Token: token, ExpiresAt: now.Add(life), DontRemember: dontRemember, User: user, ActiveOrganizationID: org}, nil
}

// SignInEmailInput is the body of POST /sign-in/email.
type SignInEmailInput struct {
	Email, Password string
	// RememberMe false makes a session that ends after a day and with the browser.
	RememberMe bool
	Client     ClientInfo
}

// SignInEmail signs a user in with email and password. Every refusal is the same answer, so it does
// not tell whether the email has an account or a password.
func (s *Accounts) SignInEmail(ctx context.Context, in SignInEmailInput) (NewSession, error) {
	if !ValidEmail(in.Email) {
		return NewSession{}, errInvalidEmail
	}
	if f := tooLong(in.Password); f != nil {
		return NewSession{}, f
	}
	var user User
	var hash string
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		if user, err = userByEmail(ctx, tx, strings.ToLower(in.Email)); err != nil {
			return err
		}
		cred, err := credentialOf(ctx, tx, user.ID)
		if err != nil {
			return err
		}
		if cred.Password != nil {
			hash = *cred.Password
		}
		return nil
	})
	if err != nil && !errors.Is(err, errGone) {
		return NewSession{}, err
	}
	if hash == "" {
		// Spend the time of a check, so a missing account is not told by the delay.
		_, _ = HashPassword(in.Password)
		return NewSession{}, errInvalidCredentials
	}
	if !VerifyPassword(hash, in.Password) {
		return NewSession{}, errInvalidCredentials
	}
	var out NewSession
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		current, err := holdPassword(ctx, tx, user.ID, hash)
		if err != nil {
			return err
		}
		out, err = s.startSession(ctx, tx, current, !in.RememberMe, in.Client)
		return err
	})
	if errors.Is(err, errGone) {
		return NewSession{}, errInvalidCredentials
	}
	return out, err
}

func tooLong(password string) *FailureError {
	if len([]rune(password)) > PasswordMaxLength {
		return errPasswordTooLong
	}
	return nil
}

// ChangePasswordInput is the body of POST /change-password.
type ChangePasswordInput struct {
	UserID       string
	Current, New string
	Client       ClientInfo
}

// ChangePassword sets a new password after checking the current one, ends every session of the user
// and starts a new one for this client.
func (s *Accounts) ChangePassword(ctx context.Context, in ChangePasswordInput) (NewSession, error) {
	if f := checkPasswordLength(in.New); f != nil {
		return NewSession{}, f
	}
	if f := tooLong(in.Current); f != nil {
		return NewSession{}, f
	}
	var cred FindCredentialAccountRow
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		cred, err = credentialOf(ctx, tx, in.UserID)
		return err
	})
	if errors.Is(err, errGone) || (err == nil && cred.Password == nil) {
		return NewSession{}, errNoCredential
	}
	if err != nil {
		return NewSession{}, err
	}
	if !VerifyPassword(*cred.Password, in.Current) {
		return NewSession{}, errInvalidPassword
	}
	hash, err := HashPassword(in.New)
	if err != nil {
		return NewSession{}, err
	}
	var out NewSession
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		current, err := holdPassword(ctx, tx, in.UserID, *cred.Password)
		if err != nil {
			return err
		}
		if err := dropUserSessions(ctx, tx, in.UserID); err != nil {
			return err
		}
		if err := setPassword(ctx, tx, cred.ID, hash, s.now()); err != nil {
			return err
		}
		out, err = s.startSession(ctx, tx, current, false, in.Client)
		return err
	})
	if errors.Is(err, errGone) {
		return NewSession{}, errInvalidPassword
	}
	return out, err
}

// SignOut deletes the session of a cookie token.
func (s *Accounts) SignOut(ctx context.Context, token string) error {
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return dropSession(ctx, tx, token) })
}

// Providers is what the login page needs to know about the sign-in methods.
type Providers struct {
	Password, SetupOpen, SetupAdminConfigured, MagicLink, Mail, Google, GitHub, SSO, PasswordReset, SignupOpen, PasswordSignup bool
	BaseURL                                                                                                                    string
}

// Providers reports the enabled sign-in methods and whether the instance waits for its first admin.
func (s *Accounts) Providers(ctx context.Context) (Providers, error) {
	p := Providers{
		Password:             s.cfg.Methods.Has(MethodPassword),
		MagicLink:            s.cfg.Methods.Has(MethodMagicLink),
		Mail:                 s.mailer.Configured(),
		PasswordReset:        s.ResetAvailable(),
		SignupOpen:           s.cfg.Signup == SignupOpen,
		PasswordSignup:       s.PasswordSignupAvailable(),
		SetupAdminConfigured: len(s.cfg.Admins) > 0,
		BaseURL:              s.cfg.BaseURL,
	}
	_, p.Google = s.cfg.Social["google"]
	_, p.GitHub = s.cfg.Social["github"]
	if s.sso != nil {
		var err error
		if p.SSO, err = s.sso(ctx); err != nil {
			return Providers{}, err
		}
	}
	if p.Password {
		err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
			var err error
			p.SetupOpen, err = noUsers(ctx, tx)
			return err
		})
		if err != nil {
			return Providers{}, err
		}
		// While the instance has no user, the first account is made at /setup.
		p.PasswordSignup = p.PasswordSignup && !p.SetupOpen
	}
	return p, nil
}

// PasswordStatus says whether password sign-in is on and the user has a password.
func (s *Accounts) PasswordStatus(ctx context.Context, userID string) (enabled, set bool, err error) {
	enabled = s.cfg.Methods.Has(MethodPassword)
	if !enabled {
		return false, false, nil
	}
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		set, err = userHasPassword(ctx, tx, userID)
		return err
	})
	return enabled, set, err
}
