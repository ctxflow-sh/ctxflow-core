package auth

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Service holds the credential checks of the auth module.
type Service struct {
	pool *db.Pool
	log  *slog.Logger
	now  func() time.Time
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log, now: time.Now}
}

// Session is a signed-in user's session.
type Session struct {
	ID                   string
	UserID               string
	Email                string
	EmailVerified        bool
	ActiveOrganizationID string
	ExpiresAt            time.Time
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
}

// RateLimitError is the refusal of a key that used its rate limit; it wraps the RATE_LIMITED error.
type RateLimitError struct {
	// RetryAfter is the seconds until the current window ends.
	RetryAfter int
}

// Error implements error.
func (e *RateLimitError) Error() string { return e.Unwrap().Error() }

// Unwrap returns the domain error the client sees.
func (e *RateLimitError) Unwrap() error {
	return apierr.New(apierr.RateLimited, "Too many requests for this key")
}

// OpenSession returns the session of a cookie token, like better-auth's getSession: it is
// UNAUTHORIZED when there is none or it expired (an expired one is deleted). With renew, a session
// that is due is renewed.
func (s *Service) OpenSession(ctx context.Context, token string, renew bool) (Session, error) {
	var out Session
	var live bool
	err := db.WithoutTenant(ctx, s.pool, false, func(ctx context.Context, tx db.Unscoped) error {
		row, err := sessionByToken(ctx, tx, token)
		if err != nil {
			return err
		}
		now := s.now()
		if row.ExpiresAt.Before(now) {
			return dropSession(ctx, tx, token)
		}
		out = sessionOf(row)
		live = true
		if renew && NeedsRefresh(row.ExpiresAt, now) {
			out.ExpiresAt = now.Add(SessionLifetime)
			out.Renewed = true
			// A session deleted meanwhile cannot be renewed.
			live, err = renewSessionRow(ctx, tx, token, out.ExpiresAt, now)
		}
		return err
	})
	if errors.Is(err, errGone) || (err == nil && !live) {
		return Session{}, apierr.NewUnauthorized()
	}
	return out, err
}

func sessionOf(row FindSessionRow) Session {
	out := Session{ID: row.ID, UserID: row.UserID, Email: row.Email, EmailVerified: row.EmailVerified, ExpiresAt: row.ExpiresAt}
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
	return Principal{Actor: ActorUser, ActorID: sess.UserID, TenantID: tenantID, Role: r}, nil
}

// KeyPrincipal checks a service key or personal token and returns who it stands for, on every
// request: the key is known, of that kind, enabled and not expired (an expired one is deleted); it
// is within its rate limit (*RateLimitError); and what it points to still allows access.
// UNAUTHORIZED for a key that is not usable (its owner or organization is gone), FORBIDDEN when it is
// valid but the project or the membership no longer allows access, UNAVAILABLE when the database
// fails.
func (s *Service) KeyPrincipal(ctx context.Context, kind KeyKind, secret string) (Principal, error) {
	p, err := s.keyPrincipal(ctx, kind, secret)
	var de *apierr.Error
	if err != nil && !errors.As(err, &de) {
		s.log.ErrorContext(ctx, "verify key", "error", err.Error())
		return Principal{}, apierr.New(apierr.Unavailable, "")
	}
	return p, err
}

// keyOutcome is what the transaction of a key check decided.
type keyOutcome struct {
	principal Principal
	// err is a refusal: the transaction commits anyway (the use is recorded, an expired key deleted).
	err error
}

func (s *Service) keyPrincipal(ctx context.Context, kind KeyKind, secret string) (Principal, error) {
	var out keyOutcome
	err := db.WithoutTenant(ctx, s.pool, false, func(ctx context.Context, tx db.Unscoped) error {
		var err error
		out, err = s.checkKey(ctx, tx, kind, secret)
		return err
	})
	if err != nil {
		return Principal{}, err
	}
	if out.err != nil {
		return Principal{}, out.err
	}
	return s.checkProject(ctx, out.principal)
}

// checkKey runs the checks that read and write the key and what it points to.
func (s *Service) checkKey(ctx context.Context, tx db.Unscoped, kind KeyKind, secret string) (keyOutcome, error) {
	refuse := func(err error) (keyOutcome, error) { return keyOutcome{err: err}, nil }
	row, err := findKey(ctx, tx, HashKey(secret))
	if errors.Is(err, errGone) {
		return refuse(apierr.NewUnauthorized())
	}
	if err != nil {
		return keyOutcome{}, err
	}
	if refusal := s.unusable(row, kind); refusal {
		// An expired or exhausted key is deleted, as the api-key plugin does.
		if row.Enabled && row.ConfigID == string(kind) {
			return refuse2(dropKey(ctx, tx, row.ID), apierr.NewUnauthorized())
		}
		return refuse(apierr.NewUnauthorized())
	}
	if ok, err := recordKeyUse(ctx, tx, row.ID); err != nil || !ok {
		if err != nil {
			return keyOutcome{}, err
		}
		return refuse(apierr.NewUnauthorized())
	}
	allowed, err := countKeyRequest(ctx, tx, row.ID, KeyRateWindow, KeyRateMax)
	if err != nil {
		return keyOutcome{}, err
	}
	if !allowed {
		return refuse(&RateLimitError{RetryAfter: RetryAfterSeconds(s.now(), KeyRateWindow)})
	}
	meta, ok := ParseKeyMetadata(kind, row.Metadata)
	if !ok {
		return refuse(apierr.NewUnauthorized())
	}
	if kind == KeyService {
		return s.serviceKey(ctx, tx, row, meta)
	}
	return s.personalToken(ctx, tx, row, meta)
}

// unusable is true when a key found by its hash cannot be used: another kind, disabled, expired or out of uses.
func (s *Service) unusable(row FindKeyByHashRow, kind KeyKind) bool {
	switch {
	case row.ConfigID != string(kind), !row.Enabled:
		return true
	case row.ExpiresAt != nil && s.now().After(*row.ExpiresAt):
		return true
	}
	return row.Remaining != nil && *row.Remaining == 0 && row.RefillAmount == nil
}

// refuse2 is a refusal that first needs a write to succeed.
func refuse2(writeErr, refusal error) (keyOutcome, error) {
	if writeErr != nil {
		return keyOutcome{}, writeErr
	}
	return keyOutcome{err: refusal}, nil
}

// serviceKey: the organization exists and is not deleted; the role is the one fixed in the key.
func (s *Service) serviceKey(ctx context.Context, tx db.Unscoped, row FindKeyByHashRow, meta KeyContext) (keyOutcome, error) {
	deleted, err := organizationDeleted(ctx, tx, row.ReferenceID)
	if errors.Is(err, errGone) || (err == nil && deleted) {
		return keyOutcome{err: apierr.NewUnauthorized()}, nil
	}
	if err != nil {
		return keyOutcome{}, err
	}
	return keyOutcome{principal: Principal{
		Actor: ActorService, ActorID: row.ID, TenantID: row.ReferenceID, Role: meta.Role, ProjectID: meta.ProjectID,
	}}, nil
}

// personalToken: the organization of the token exists and is not deleted, and the user still is a
// member of it; the role is read from the membership now, never from the token.
func (s *Service) personalToken(ctx context.Context, tx db.Unscoped, row FindKeyByHashRow, meta KeyContext) (keyOutcome, error) {
	deleted, err := organizationDeleted(ctx, tx, meta.OrganizationID)
	if errors.Is(err, errGone) || (err == nil && deleted) {
		return keyOutcome{err: apierr.NewUnauthorized()}, nil
	}
	if err != nil {
		return keyOutcome{}, err
	}
	m, err := membershipOf(ctx, tx, row.ReferenceID, meta.OrganizationID)
	if errors.Is(err, errGone) {
		return keyOutcome{err: apierr.NewForbidden("Not a member of the organization of this token")}, nil
	}
	if err != nil {
		return keyOutcome{}, err
	}
	if m.Deleted {
		return keyOutcome{err: apierr.NewForbidden("This organization was deleted")}, nil
	}
	role, ok := ParseRole(m.Role)
	if !ok {
		return keyOutcome{err: apierr.NewForbidden("")}, nil
	}
	return keyOutcome{principal: Principal{Actor: ActorUser, ActorID: row.ReferenceID, TenantID: meta.OrganizationID, Role: role}}, nil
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

// read runs fn in a read-only transaction outside any tenant (the tables of the better-auth plugins have no policy).
func (s *Service) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, true, fn)
}

// write runs fn in a read-write transaction outside any tenant.
func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, false, fn)
}
