package credentials

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

const (
	secretLength   = 64 // characters after the prefix, as the api-key plugin generates
	startLength    = 4  // characters of the secret kept after the prefix, to recognise a key in a list
	idLength       = 32
	sweepEvery     = 10 * time.Second
	secretAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	idAlphabet     = secretAlphabet + "0123456789"
)

// Service holds the use cases of the credentials module.
type Service struct {
	pool           *db.Pool
	log            *slog.Logger
	trail          audit.Source
	maxServiceDays int
	// confirmEmail is true when the instance can mail: a personal token then needs a confirmed email.
	confirmEmail bool
	now          func() time.Time
	lastSweep    atomic.Int64 // unix nanoseconds of the last sweep of expired keys
}

// NewService returns a Service that works on pool. maxServiceDays is the longest life of a service key
// (ParseServiceMaxDays); confirmEmail is true when the instance can mail.
func NewService(pool *db.Pool, trail audit.Source, log *slog.Logger, maxServiceDays int, confirmEmail bool) *Service {
	return &Service{pool: pool, trail: trail, log: log, maxServiceDays: maxServiceDays, confirmEmail: confirmEmail, now: time.Now}
}

// Creator is who creates a credential.
type Creator struct {
	// TenantID is the organization of the caller.
	TenantID string
	// UserID is the signed-in user; empty for a service key, which cannot create credentials.
	UserID string
	// Role is the role of the caller in TenantID.
	Role string
	// EmailVerified is true when the user has verified the email.
	EmailVerified bool
}

// NewServiceKey is the request to create a service key.
type NewServiceKey struct {
	Name          string
	Role          string
	ProjectID     string
	ExpiresInDays *int
}

// NewPersonalToken is the request to create a personal token.
type NewPersonalToken struct {
	Name          string
	ExpiresInDays *int
}

// Created is a credential with the secret it was minted with, which exists nowhere else.
type Created struct {
	Credential Credential
	Secret     string
}

// ListServiceKeys returns the service keys of the organization, newest first (revoked and expired ones included).
func (s *Service) ListServiceKeys(ctx context.Context, tenantID string) (out []Credential, err error) {
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		out, err = listOwned(ctx, tx, KindService, tenantID)
		return err
	})
	return out, err
}

// CreateServiceKey creates a service key owned by the organization. The role may not exceed the creator's, a
// project must exist in the organization, and the expiry follows the instance policy.
func (s *Service) CreateServiceKey(ctx context.Context, c Creator, in NewServiceKey) (Created, error) {
	if c.UserID == "" {
		return Created{}, apierr.NewForbidden("This action needs a signed-in user")
	}
	if !CeilingAllows(c.Role, in.Role) {
		return Created{}, apierr.NewForbidden("A key cannot have a role above yours (" + c.Role + "); asked for " + in.Role)
	}
	days, err := s.expiry(KindService, in.ExpiresInDays)
	if err != nil {
		return Created{}, err
	}
	if in.ProjectID != "" {
		err := db.WithTenant(ctx, s.pool, c.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
			return assertProject(ctx, tx, c.TenantID, in.ProjectID)
		})
		if err != nil {
			return Created{}, err
		}
	}
	meta, err := MetadataJSON(ServiceMetadata{Role: in.Role, ProjectID: in.ProjectID, CreatedBy: c.UserID})
	if err != nil {
		return Created{}, err
	}
	return s.mint(ctx, mintRequest{
		kind: KindService, referenceID: c.TenantID, name: in.Name, days: days, metadata: meta,
		tenantID: c.TenantID, by: c.UserID, action: audit.ServiceKeyCreated, projectID: in.ProjectID, role: in.Role,
	})
}

// RevokeServiceKey revokes a service key of the organization, whoever created it; NOT_FOUND for the key of another one.
func (s *Service) RevokeServiceKey(ctx context.Context, c tenant.Context, keyID string) (out Credential, err error) {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Credential{}, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		if out, err = disableOwned(ctx, tx, KindService, c.TenantID, keyID, "Key not found"); err != nil {
			return err
		}
		meta, err := ParseServiceMetadata(out.Metadata)
		if err != nil {
			// A key whose metadata cannot be read is still revoked; the row has no project and no role.
			meta = ServiceMetadata{}
		}
		e := credentialEvent(audit.ServiceKeyRevoked, out)
		e.ProjectID, e.Before = meta.ProjectID, fieldsOf(out, meta.Role)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// DeleteServiceKey removes a service key that was never handed out, only to undo a creation whose next step failed;
// no error when it is gone. A key in use is revoked (RevokeServiceKey), not deleted.
func (s *Service) DeleteServiceKey(ctx context.Context, tenantID, keyID string) error {
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return deleteOwned(ctx, tx, KindService, tenantID, keyID)
	})
}

// ListPersonalTokens returns the personal tokens of the user, in every organization, newest first.
func (s *Service) ListPersonalTokens(ctx context.Context, userID string) (out []Credential, err error) {
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		out, err = listOwned(ctx, tx, KindPersonal, userID)
		return err
	})
	return out, err
}

// CreatePersonalToken creates a personal token of the user, fixed to the organization of the creator; it expires in
// at most a year.
func (s *Service) CreatePersonalToken(ctx context.Context, c Creator, in NewPersonalToken) (Created, error) {
	if c.UserID == "" {
		return Created{}, apierr.NewForbidden("This action needs a signed-in user")
	}
	if err := auth.RequireConfirmedEmail(s.confirmEmail, c.EmailVerified); err != nil {
		return Created{}, err
	}
	days, err := s.expiry(KindPersonal, in.ExpiresInDays)
	if err != nil {
		return Created{}, err
	}
	meta, err := MetadataJSON(PersonalMetadata{OrganizationID: c.TenantID})
	if err != nil {
		return Created{}, err
	}
	return s.mint(ctx, mintRequest{
		kind: KindPersonal, referenceID: c.UserID, name: in.Name, days: days, metadata: meta,
		tenantID: c.TenantID, by: c.UserID, action: audit.PersonalTokenCreated,
	})
}

// RevokePersonalToken revokes a personal token of the user; NOT_FOUND for the token of another user.
func (s *Service) RevokePersonalToken(ctx context.Context, userID, keyID string) (out Credential, err error) {
	tenantID, err := s.tokenOrganization(ctx, userID, keyID)
	if err != nil {
		return Credential{}, err
	}
	// A token with no organization (or none of the user: the revocation answers NOT_FOUND) has no trail.
	if tenantID == "" {
		err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
			out, err = disableOwned(ctx, tx, KindPersonal, userID, keyID, "Token not found")
			return err
		})
		return out, err
	}
	rec, err := s.trail.For(ctx, tenantID, audit.UserActor(userID))
	if err != nil {
		return Credential{}, err
	}
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		if out, err = disableOwned(ctx, tx, KindPersonal, userID, keyID, "Token not found"); err != nil {
			return err
		}
		e := credentialEvent(audit.PersonalTokenRevoked, out)
		e.Before = fieldsOf(out, "")
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// tokenOrganization is the organization a personal token of the user is fixed to, "" for none.
func (s *Service) tokenOrganization(ctx context.Context, userID, keyID string) (string, error) {
	tokens, err := s.ListPersonalTokens(ctx, userID)
	if err != nil {
		return "", err
	}
	for _, t := range tokens {
		if t.ID != keyID {
			continue
		}
		meta, err := ParsePersonalMetadata(t.Metadata)
		if err != nil {
			meta = PersonalMetadata{} // unreadable: the token is still revoked
		}
		return meta.OrganizationID, nil
	}
	return "", nil
}

func (s *Service) expiry(kind Kind, requested *int) (int, error) {
	days, msg := ResolveExpiryDays(kind, requested, s.maxServiceDays)
	if msg != "" {
		return 0, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"expiresInDays"}, Message: msg}})
	}
	return days, nil
}

// mintRequest is a credential to mint and what the audit trail says of it.
type mintRequest struct {
	kind              Kind
	referenceID, name string
	days              int
	metadata          string
	// tenantID is the organization of the credential, by the user who creates it.
	tenantID, by string
	action       audit.Action
	// projectID and role are those of a service key.
	projectID, role string
}

// mint generates a secret, stores its hash as the api-key plugin does and returns the row with the secret.
func (s *Service) mint(ctx context.Context, in mintRequest) (Created, error) {
	s.sweepExpired(ctx)
	secret, err := randx.String(secretLength, secretAlphabet)
	if err != nil {
		return Created{}, err
	}
	id, err := randx.String(idLength, idAlphabet)
	if err != nil {
		return Created{}, err
	}
	prefix := prefixes[in.kind]
	secret = prefix + secret
	now := s.now()
	key := newKey{
		ID: id, Kind: in.kind, Name: in.name, ReferenceID: in.referenceID, Prefix: prefix,
		Start:   secret[:len(prefix)+startLength],
		KeyHash: secretbox.SHA256Base64(secret), ExpiresAt: now.Add(time.Duration(in.days) * 24 * time.Hour), Now: now, Metadata: in.metadata,
	}
	rec, err := s.trail.For(ctx, in.tenantID, audit.UserActor(in.by))
	if err != nil {
		return Created{}, err
	}
	var row Credential
	err = db.WithTenant(ctx, s.pool, in.tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		if row, err = insert(ctx, tx, key); err != nil {
			return err
		}
		e := credentialEvent(in.action, row)
		e.ProjectID, e.After, e.Secrets = in.projectID, fieldsOf(row, in.role), []audit.Secret{audit.SecretSet("secret")}
		return rec.Record(ctx, tx, e)
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Credential: row, Secret: secret}, nil
}

// fieldsOf is what the audit trail holds of a credential: its id, name and public start, never its secret or hash.
func fieldsOf(c Credential, role string) audit.KeyFields {
	return audit.KeyFields{ID: c.ID, Name: ptrx.Or(c.Name), Prefix: ptrx.Or(c.Start), Role: role}
}

func credentialEvent(action audit.Action, c Credential) audit.Event {
	return audit.Event{Action: action, TargetID: c.ID, TargetLabel: ptrx.Or(c.Name)}
}

// sweepExpired removes the expired keys, at most once every sweepEvery; like the api-key plugin it is best effort.
func (s *Service) sweepExpired(ctx context.Context) {
	now := s.now().UnixNano()
	last := s.lastSweep.Load()
	if now-last < int64(sweepEvery) || !s.lastSweep.CompareAndSwap(last, now) {
		return
	}
	err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) error { return deleteExpired(ctx, tx) })
	if err != nil {
		s.log.Error("delete expired credentials failed", "error", err.Error())
	}
}

// read runs fn in a read-only transaction outside any tenant (the apikey table has no policy).
func (s *Service) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.Snapshot, fn)
}

// write runs fn in a read-write transaction outside any tenant.
func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}
