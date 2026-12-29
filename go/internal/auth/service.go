package auth

import (
	"context"
	"errors"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Service holds the credential checks of the auth module.
type Service struct {
	pool *db.Pool
	now  func() time.Time
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool, now: time.Now}
}

// Session is a signed-in user's session.
type Session struct {
	ID                   string
	UserID               string
	Email                string
	EmailVerified        bool
	ActiveOrganizationID string
	ExpiresAt            time.Time
	// Token is the cookie token of the session.
	Token                string
	CreatedAt, UpdatedAt time.Time
	IPAddress, UserAgent string
	// UserName, UserImage and the user dates complete the user of the session.
	UserName, UserImage          string
	UserCreatedAt, UserUpdatedAt time.Time
	// Renewed is true when this read renewed the session: the cookie has to be written again.
	Renewed bool
}

// Actor tells who acts: a user or a service key.
type Actor string

// The actors.
const (
	ActorUser    Actor = "user"
	ActorService Actor = "service"
)

// Principal is who calls and in which organization.
type Principal struct {
	Actor Actor
	// ActorID is the user id for a user and the key id for a service key.
	ActorID  string
	TenantID string
	Role     Role
	// ProjectID is set for a key limited to one project.
	ProjectID string
	// CredentialID is the id of the key, or the client id of an OAuth token; empty for a session.
	CredentialID string
	// ExpiresAt is the expiry of an OAuth access token; zero for any other credential.
	ExpiresAt time.Time
	// EmailVerified is true when the actor is a user who has verified the email.
	EmailVerified bool
}

// RateLimitError is the refusal of a key or an access token that used its rate limit; it wraps the RATE_LIMITED error.
type RateLimitError struct {
	// RetryAfter is the seconds until the current window ends.
	RetryAfter int
}

// Error implements error.
func (e *RateLimitError) Error() string { return e.Unwrap().Error() }

// Unwrap returns the domain error the client sees.
func (e *RateLimitError) Unwrap() error {
	return apierr.New(apierr.RateLimited, "Too many requests for this credential")
}

// OpenSession returns the session of a cookie token, it is
// UNAUTHORIZED when there is none or it expired (an expired one is deleted). With renew, a session
// that is due is renewed. A session that needs neither is read in a read-only transaction.
func (s *Service) OpenSession(ctx context.Context, token string, renew bool) (Session, error) {
	var row FindSessionRow
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		row, err = sessionByToken(ctx, tx, token)
		return err
	})
	if errors.Is(err, errGone) {
		return Session{}, apierr.NewUnauthorized()
	}
	if err != nil {
		return Session{}, err
	}
	now := s.now()
	out := sessionOf(row)
	out.Token = token
	switch {
	case row.ExpiresAt.Before(now):
		if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return dropSession(ctx, tx, token) }); err != nil {
			return Session{}, err
		}
		return Session{}, apierr.NewUnauthorized()
	case renew && NeedsRefresh(row.ExpiresAt, now):
		next := now.Add(SessionLifetime)
		var live bool
		err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			var err error
			live, err = renewSessionRow(ctx, tx, token, next, now)
			return err
		})
		if err != nil {
			return Session{}, err
		}
		if !live { // deleted meanwhile
			return Session{}, apierr.NewUnauthorized()
		}
		out.ExpiresAt, out.UpdatedAt, out.Renewed = next, now, true
	}
	return out, nil
}

func sessionOf(row FindSessionRow) Session {
	out := Session{
		ID: row.ID, UserID: row.UserID, Email: row.Email, EmailVerified: row.EmailVerified, ExpiresAt: row.ExpiresAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, UserName: row.Name, UserCreatedAt: row.UserCreatedAt, UserUpdatedAt: row.UserUpdatedAt,
	}
	if row.IpAddress != nil {
		out.IPAddress = *row.IpAddress
	}
	if row.UserAgent != nil {
		out.UserAgent = *row.UserAgent
	}
	if row.Image != nil {
		out.UserImage = *row.Image
	}
	if row.ActiveOrganizationID != nil {
		out.ActiveOrganizationID = *row.ActiveOrganizationID
	}
	return out
}

// SessionPrincipal is the tenant of a session: the active organization and the role of the user
// there, read from the membership of that very organization. NO_ACTIVE_ORGANIZATION without one;
// FORBIDDEN when the user is no longer a member or the organization was deleted (the active
// organization is then dropped from the session, so the UI re-onboards).
func (s *Service) SessionPrincipal(ctx context.Context, sess Session) (Principal, error) {
	tenantID := sess.ActiveOrganizationID
	if tenantID == "" {
		return Principal{}, apierr.New(apierr.NoActiveOrganization, "")
	}
	var role string
	var gone, deleted bool
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		m, err := membershipOf(ctx, tx, sess.UserID, tenantID)
		gone, deleted, role = errors.Is(err, errGone), m.Deleted, m.Role
		if gone {
			return nil
		}
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	if gone || deleted {
		if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			return resetActiveOrganization(ctx, tx, sess.ID, tenantID)
		}); err != nil {
			return Principal{}, err
		}
		if gone {
			return Principal{}, apierr.NewForbidden("Not a member of the active organization")
		}
		return Principal{}, apierr.NewForbidden("This organization was deleted")
	}
	r, ok := ParseRole(role)
	if !ok {
		return Principal{}, apierr.NewForbidden("")
	}
	return Principal{Actor: ActorUser, ActorID: sess.UserID, TenantID: tenantID, Role: r, EmailVerified: sess.EmailVerified}, nil
}

// KeyPrincipal checks a service key or personal token and returns who it stands for, on every
// request: the key is known, of that kind, enabled and not expired (an expired one is deleted); it
// is within its rate limit (*RateLimitError); and what it points to still allows access.
// UNAUTHORIZED for a key that is not usable (its owner or organization is gone), FORBIDDEN when it is
// valid but the project or the membership no longer allows access. A database failure is returned as
// is (a 500).
//
// The checks run in short transactions, and the one statement that writes the key (the rate window and
// its use) is a transaction of its own, so concurrent requests of one key wait for each other only for
// that statement and not for the reads.
func (s *Service) KeyPrincipal(ctx context.Context, kind KeyKind, secret string) (Principal, error) {
	row, err := s.usableKey(ctx, kind, secret)
	if err != nil {
		return Principal{}, err
	}
	if err := s.countRequest(ctx, row.ID); err != nil {
		return Principal{}, err
	}
	meta, ok := ParseKeyMetadata(kind, row.Metadata)
	if !ok {
		return Principal{}, apierr.NewUnauthorized()
	}
	var p Principal
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		if kind == KeyService {
			p, err = s.serviceKey(ctx, tx, row, meta)
		} else {
			p, err = s.personalToken(ctx, tx, row, meta)
		}
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	return s.checkProject(ctx, p)
}

// usableKey finds the key by its hash and refuses one that cannot be used. An expired or exhausted
// key is deleted, as the api-key plugin does.
func (s *Service) usableKey(ctx context.Context, kind KeyKind, secret string) (FindKeyByHashRow, error) {
	var row FindKeyByHashRow
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		row, err = findKey(ctx, tx, secretbox.SHA256Base64(secret))
		return err
	})
	if errors.Is(err, errGone) {
		return row, apierr.NewUnauthorized()
	}
	if err != nil {
		return row, err
	}
	if row.ConfigID != string(kind) || !row.Enabled {
		return row, apierr.NewUnauthorized()
	}
	if s.spent(row) {
		err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return dropKey(ctx, tx, row.ID) })
		if err != nil {
			return row, err
		}
		return row, apierr.NewUnauthorized()
	}
	return row, nil
}

// spent is true when a key is expired or out of uses.
func (s *Service) spent(row FindKeyByHashRow) bool {
	if row.ExpiresAt != nil && s.now().After(*row.ExpiresAt) {
		return true
	}
	return row.Remaining != nil && *row.Remaining == 0 && row.RefillAmount == nil
}

// countRequest counts the request against the rate limit and records the use of the key, in one UPDATE.
func (s *Service) countRequest(ctx context.Context, id string) error {
	var allowed, exists bool
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		allowed, err = countKeyRequest(ctx, tx, id, KeyRateWindow, KeyRateMax)
		return err
	})
	if err != nil || allowed {
		return err
	}
	// No row was updated: the limit is reached, or the key was deleted meanwhile.
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		_, err := hasKey(ctx, tx, id)
		exists = err == nil
		if errors.Is(err, errGone) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	if !exists {
		return apierr.NewUnauthorized()
	}
	return &RateLimitError{RetryAfter: RetryAfterSeconds(s.now(), KeyRateWindow)}
}

// serviceKey: the organization exists and is not deleted; the role is the one fixed in the key.
func (s *Service) serviceKey(ctx context.Context, tx db.Unscoped, row FindKeyByHashRow, meta KeyContext) (Principal, error) {
	deleted, err := organizationDeleted(ctx, tx, row.ReferenceID)
	if errors.Is(err, errGone) || (err == nil && deleted) {
		return Principal{}, apierr.NewUnauthorized()
	}
	if err != nil {
		return Principal{}, err
	}
	return Principal{Actor: ActorService, ActorID: row.ID, TenantID: row.ReferenceID, Role: meta.Role, ProjectID: meta.ProjectID, CredentialID: row.ID}, nil
}

// personalToken: the organization of the token exists and is not deleted, and the user still is a
// member of it; the role is read from the membership now, never from the token.
func (s *Service) personalToken(ctx context.Context, tx db.Unscoped, row FindKeyByHashRow, meta KeyContext) (Principal, error) {
	deleted, err := organizationDeleted(ctx, tx, meta.OrganizationID)
	if errors.Is(err, errGone) || (err == nil && deleted) {
		return Principal{}, apierr.NewUnauthorized()
	}
	if err != nil {
		return Principal{}, err
	}
	m, err := membershipOf(ctx, tx, row.ReferenceID, meta.OrganizationID)
	if errors.Is(err, errGone) {
		return Principal{}, apierr.NewForbidden("Not a member of the organization of this token")
	}
	if err != nil {
		return Principal{}, err
	}
	if m.Deleted {
		return Principal{}, apierr.NewForbidden("This organization was deleted")
	}
	role, ok := ParseRole(m.Role)
	if !ok {
		return Principal{}, apierr.NewForbidden("")
	}
	return Principal{Actor: ActorUser, ActorID: row.ReferenceID, TenantID: meta.OrganizationID, Role: role, CredentialID: row.ID, EmailVerified: m.EmailVerified}, nil
}

// checkProject refuses a key limited to a project that no longer exists in its organization.
func (s *Service) checkProject(ctx context.Context, p Principal) (Principal, error) {
	if p.ProjectID == "" {
		return p, nil
	}
	var exists bool
	err := db.WithTenant(ctx, s.pool, p.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		var err error
		exists, err = hasProject(ctx, tx, p.TenantID, p.ProjectID)
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	if !exists {
		return Principal{}, apierr.NewForbidden("The project of this key no longer exists")
	}
	return p, nil
}

// read runs fn in a read-only transaction outside any tenant (the account tables have no policy).
func (s *Service) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.Snapshot, fn)
}

// write runs fn in a read-write transaction outside any tenant.
func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}
