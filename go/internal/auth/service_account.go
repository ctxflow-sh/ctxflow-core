package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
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
	// BaseURL is the public URL of the app (BETTER_AUTH_URL).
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
	log     *slog.Logger
	now     func() time.Time
}

// NewAccounts returns the account use cases. deleter may be nil: the account delete by link is then
// answered 501.
func NewAccounts(pool *db.Pool, cfg AccountsConfig, mailer Mailer, deleter AccountDeleter, log *slog.Logger) *Accounts {
	return &Accounts{pool: pool, cfg: cfg, mailer: mailer, deleter: deleter, log: log, now: time.Now}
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
	var ip, ua *string
	if c.IP != "" {
		ip = &c.IP
	}
	if c.UserAgent != "" {
		ua = &c.UserAgent
	}
	return ip, ua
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
	org, err := createSessionRow(ctx, tx, newSession{ID: id, Token: token, UserID: user.ID, ExpiresAt: now.Add(life), IPAddress: ip, UserAgent: ua}, now)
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
		var err error
		out, err = s.startSession(ctx, tx, user, !in.RememberMe, in.Client)
		return err
	})
	return out, err
}

func tooLong(password string) *Failure {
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
	var user User
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		if user, err = userByID(ctx, tx, in.UserID); err != nil {
			return err
		}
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
		if err := dropUserSessions(ctx, tx, in.UserID); err != nil {
			return err
		}
		if err := setPassword(ctx, tx, cred.ID, hash, s.now()); err != nil {
			return err
		}
		var err error
		out, err = s.startSession(ctx, tx, user, false, in.Client)
		return err
	})
	return out, err
}

// SignOut deletes the session of a cookie token.
func (s *Accounts) SignOut(ctx context.Context, token string) error {
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return dropSession(ctx, tx, token) })
}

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

// SignUp creates the account of the first admin or of an invitation holder, verified and signed in.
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
	user, err := createUserRow(ctx, tx, newUser{ID: id, Name: in.Name, Email: email, EmailVerified: true}, now)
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

// Providers is what the login page needs to know about the sign-in methods.
type Providers struct {
	Password, SetupOpen, SetupAdminConfigured, MagicLink, Mail, Google, GitHub bool
}

// Providers reports the enabled sign-in methods and whether the instance waits for its first admin.
func (s *Accounts) Providers(ctx context.Context) (Providers, error) {
	p := Providers{
		Password:             s.cfg.Methods.Has(MethodPassword),
		MagicLink:            s.cfg.Methods.Has(MethodMagicLink),
		Mail:                 s.mailer.Configured(),
		SetupAdminConfigured: len(s.cfg.Admins) > 0,
	}
	_, p.Google = s.cfg.Social["google"]
	_, p.GitHub = s.cfg.Social["github"]
	if p.Password {
		err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
			var err error
			p.SetupOpen, err = noUsers(ctx, tx)
			return err
		})
		if err != nil {
			return Providers{}, err
		}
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
