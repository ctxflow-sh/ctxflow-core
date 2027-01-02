package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

func userByEmail(ctx context.Context, tx db.Unscoped, email string) (User, error) {
	row, err := New(db.Q(tx)).FindUserByEmail(ctx, email)
	return lookup.Or(row, err, "find user by email", errGone)
}

func userByID(ctx context.Context, tx db.Unscoped, id string) (User, error) {
	row, err := New(db.Q(tx)).FindUserByID(ctx, id)
	return lookup.Or(row, err, "find user", errGone)
}

// credentialOf returns the password account of a user; errGone when there is none.
func credentialOf(ctx context.Context, tx db.Unscoped, userID string) (FindCredentialAccountRow, error) {
	row, err := New(db.Q(tx)).FindCredentialAccount(ctx, userID)
	return lookup.Or(row, err, "find credential", errGone)
}

func providerAccount(ctx context.Context, tx db.Unscoped, provider, accountID string) (FindProviderAccountRow, error) {
	row, err := New(db.Q(tx)).FindProviderAccount(ctx, FindProviderAccountParams{ProviderID: provider, AccountID: accountID})
	return lookup.Or(row, err, "find provider account", errGone)
}

// newUser is a row to insert into the user table.
type newUser struct {
	ID, Name, Email string
	EmailVerified   bool
	Image           *string
}

// errEmailTaken says that an account with the email exists already.
var errEmailTaken = errors.New("auth: email taken")

func createUserRow(ctx context.Context, tx db.Unscoped, u newUser, now time.Time) (User, error) {
	row, err := New(db.Q(tx)).InsertUser(ctx, InsertUserParams{
		ID: u.ID, Name: u.Name, Email: u.Email, EmailVerified: u.EmailVerified, Image: u.Image, Now: now,
	})
	if _, ok := db.UniqueViolation(err); ok {
		return User{}, errEmailTaken
	}
	if err != nil {
		return User{}, fmt.Errorf("insert user: %w", err)
	}
	return row, nil
}

// newAccount is a row to insert into the account table.
type newAccount struct {
	ID, AccountID, ProviderID, UserID  string
	Password                           *string
	AccessToken, RefreshToken, IDToken *string
	AccessTokenExpiresAt               *time.Time
	Scope                              *string
}

func createAccountRow(ctx context.Context, tx db.Unscoped, a newAccount, now time.Time) error {
	err := New(db.Q(tx)).InsertAccount(ctx, InsertAccountParams{
		ID: a.ID, AccountID: a.AccountID, ProviderID: a.ProviderID, UserID: a.UserID, Password: a.Password,
		AccessToken: a.AccessToken, RefreshToken: a.RefreshToken, IDToken: a.IDToken,
		AccessTokenExpiresAt: a.AccessTokenExpiresAt, Scope: a.Scope, Now: now,
	})
	if err != nil {
		return fmt.Errorf("insert account: %w", err)
	}
	return nil
}

func setPassword(ctx context.Context, tx db.Unscoped, accountID, hash string, now time.Time) error {
	if err := New(db.Q(tx)).UpdateAccountPassword(ctx, UpdateAccountPasswordParams{ID: accountID, Password: &hash, Now: now}); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	return nil
}

// newSession is a row to insert into the session table.
type newSession struct {
	ID, Token, UserID    string
	ExpiresAt            time.Time
	IPAddress, UserAgent *string
	// OrganizationID is the organization the session starts in; nil for the oldest live one of the user.
	OrganizationID *string
}

// createSessionRow stores a session that starts in the organization of s, else in the oldest live one of the user,
// and returns that organization id (empty for none).
func createSessionRow(ctx context.Context, tx db.Unscoped, s newSession, now time.Time) (string, error) {
	row, err := New(db.Q(tx)).InsertSession(ctx, InsertSessionParams{
		ID: s.ID, ExpiresAt: s.ExpiresAt, Token: s.Token, Now: now, IpAddress: s.IPAddress, UserAgent: s.UserAgent, UserID: s.UserID,
		OrganizationID: s.OrganizationID,
	})
	if err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}
	if row.ActiveOrganizationID == nil {
		return "", nil
	}
	return *row.ActiveOrganizationID, nil
}

func dropUserSessions(ctx context.Context, tx db.Unscoped, userID string) error {
	if err := New(db.Q(tx)).DeleteSessionsOfUser(ctx, userID); err != nil {
		return fmt.Errorf("delete sessions of user: %w", err)
	}
	return nil
}

// setupLockKey is the advisory lock key of the first-admin setup ("ctxflow" as digits of the name).
const setupLockKey int64 = 0x6374786601

func lockSetup(ctx context.Context, tx db.Unscoped) error {
	if err := New(db.Q(tx)).AcquireSetupLock(ctx, setupLockKey); err != nil {
		return fmt.Errorf("lock setup: %w", err)
	}
	return nil
}

// lockUserRow reads a user and holds the row alone until the transaction ends; errGone when there is none.
func lockUserRow(ctx context.Context, tx db.Unscoped, id string) (User, error) {
	row, err := New(db.Q(tx)).LockUser(ctx, id)
	return lookup.Or(row, err, "lock user", errGone)
}

// holdPassword holds the user until the transaction ends and returns it, so that what follows a password check does not
// run beside a proof of the mailbox. It is errGone when hash, the one that was checked, is no longer the password.
func holdPassword(ctx context.Context, tx db.Unscoped, userID, hash string) (User, error) {
	row, err := New(db.Q(tx)).HoldUser(ctx, userID)
	user, err := lookup.Or(row, err, "hold user", errGone)
	if err != nil {
		return User{}, err
	}
	cred, err := credentialOf(ctx, tx, userID)
	if err != nil {
		return User{}, err
	}
	if cred.Password == nil || *cred.Password != hash {
		return User{}, errGone
	}
	return user, nil
}

// promoteUnproven is for a caller that has proof of control of the mailbox of the user. It holds the user until the
// transaction ends and returns it verified. An account that was not verified first loses everything that gives access
// to it, because whoever made it never proved the email. A verified account loses nothing.
func promoteUnproven(ctx context.Context, tx db.Unscoped, userID string, now time.Time) (User, error) {
	user, err := lockUserRow(ctx, tx, userID)
	if err != nil || user.EmailVerified {
		return user, err
	}
	if err := dropAccess(ctx, tx, userID); err != nil {
		return User{}, err
	}
	user.EmailVerified = true
	return user, markVerified(ctx, tx, userID, now)
}

// dropAccess deletes every way into the account of a user: passwords and linked providers, sessions, personal tokens,
// handed-over reset links and OAuth grants (consents first, then the tokens: the lock order of whoever deletes grants).
func dropAccess(ctx context.Context, tx db.Unscoped, userID string) error {
	// A reset link that was handed over may be in the hands of whoever made the account. A mailed one is not.
	handedOver, err := json.Marshal(resetRecord{UserID: userID, Channel: ResetChannelOperator})
	if err != nil {
		return fmt.Errorf("encode reset: %w", err)
	}
	q := New(db.Q(tx))
	for _, drop := range []func() error{
		func() error { return q.DeleteConsentsOfUser(ctx, userID) },
		func() error { return q.DeleteRefreshTokensOfUser(ctx, userID) },
		func() error { return q.DeleteAccessTokensOfUser(ctx, userID) },
		func() error {
			return q.DeleteKeysOfReference(ctx, DeleteKeysOfReferenceParams{ConfigID: string(KeyPersonal), ReferenceID: userID})
		},
		func() error {
			return q.DeleteVerificationsOfValue(ctx, DeleteVerificationsOfValueParams{Prefix: resetIdentifier, Value: string(handedOver)})
		},
		func() error { return q.DeleteAccountsOfUser(ctx, userID) },
		func() error { return q.DeleteSessionsOfUser(ctx, userID) },
	} {
		if err := drop(); err != nil {
			return fmt.Errorf("drop the access of a user: %w", err)
		}
	}
	return nil
}

func dropUser(ctx context.Context, tx db.Unscoped, id string) error {
	if err := New(db.Q(tx)).DeleteUser(ctx, id); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

func storeVerification(ctx context.Context, tx db.Unscoped, id, identifier, value string, expiresAt, now time.Time) error {
	err := New(db.Q(tx)).InsertVerification(ctx, InsertVerificationParams{ID: id, Identifier: identifier, Value: value, ExpiresAt: expiresAt, Now: now})
	if err != nil {
		return fmt.Errorf("insert verification: %w", err)
	}
	return nil
}

// verificationValue reads a live verification without consuming it; errGone when there is none.
func verificationValue(ctx context.Context, tx db.Unscoped, identifier string) (string, error) {
	v, err := New(db.Q(tx)).FindVerification(ctx, identifier)
	return lookup.Or(v, err, "find verification", errGone)
}

// takeVerification deletes a verification and returns its value; errGone when there is none or it expired.
func takeVerification(ctx context.Context, tx db.Unscoped, identifier string) (string, error) {
	row, err := New(db.Q(tx)).ConsumeVerification(ctx, identifier)
	row, err = lookup.Or(row, err, "consume verification", errGone)
	if err != nil {
		return "", err
	}
	if !row.Live {
		return "", errGone
	}
	return row.Value, nil
}

func noUsers(ctx context.Context, tx db.Unscoped) (bool, error) {
	none, err := New(db.Q(tx)).NoUsersYet(ctx)
	if err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return none, nil
}

func userHasPassword(ctx context.Context, tx db.Unscoped, userID string) (bool, error) {
	has, err := New(db.Q(tx)).HasPassword(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("find password: %w", err)
	}
	return has, nil
}

// inviter is who sent an invitation, as the instance-admin rule reads them.
type inviter struct {
	Email    string
	Verified bool
}

// pendingInviter returns the inviter of a pending invitation to email (of the one with id, when
// given); errGone when there is none.
func pendingInviter(ctx context.Context, tx db.Unscoped, email, id string) (inviter, error) {
	var idArg *string
	if id != "" {
		idArg = &id
	}
	row, err := New(db.Q(tx)).PendingInvitationInviter(ctx, PendingInvitationInviterParams{Email: email, ID: idArg})
	row, err = lookup.Or(row, err, "find invitation", errGone)
	return inviter{Email: row.Email, Verified: row.EmailVerified}, err
}

// ownedOrganization is an organization of a user and how many members and owners it has.
type ownedOrganization struct {
	Name           string
	Members, Owner int64
	IsOwner        bool
}

func organizationsOf(ctx context.Context, tx db.Unscoped, userID string) ([]ownedOrganization, error) {
	rows, err := New(db.Q(tx)).AccountOrganizations(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list organizations of user: %w", err)
	}
	return slicesx.Map(rows, func(r AccountOrganizationsRow) ownedOrganization {
		return ownedOrganization{Name: r.Name, Members: r.Members, Owner: r.Owners, IsOwner: r.IsOwner}
	}), nil
}

// markVerified marks the email of a user as proven, and nothing else.
func markVerified(ctx context.Context, tx db.Unscoped, userID string, now time.Time) error {
	if err := New(db.Q(tx)).MarkUserVerified(ctx, MarkUserVerifiedParams{ID: userID, Now: now}); err != nil {
		return fmt.Errorf("mark user verified: %w", err)
	}
	return nil
}

func holdSignInEmail(ctx context.Context, tx db.Unscoped, email string) error {
	if err := New(db.Q(tx)).LockSignInEmail(ctx, email); err != nil {
		return fmt.Errorf("lock sign-in: %w", err)
	}
	return nil
}
