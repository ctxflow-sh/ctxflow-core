package credentials

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"math/big"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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
	maxServiceDays int
	now            func() time.Time
	lastSweep      atomic.Int64 // unix nanoseconds of the last sweep of expired keys
}

// NewService returns a Service that works on pool. maxServiceDays is the longest life of a service key
// (ParseServiceMaxDays).
func NewService(pool *db.Pool, log *slog.Logger, maxServiceDays int) *Service {
	return &Service{pool: pool, log: log, maxServiceDays: maxServiceDays, now: time.Now}
}

// Creator is who creates a credential.
type Creator struct {
	// TenantID is the organization of the caller.
	TenantID string
	// UserID is the signed-in user; empty for a service key, which cannot create credentials.
	UserID string
	// Role is the role of the caller in TenantID.
	Role string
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
	return s.mint(ctx, KindService, c.TenantID, in.Name, days, meta)
}

// RevokeServiceKey revokes a service key of the organization, whoever created it; NOT_FOUND for the key of another one.
func (s *Service) RevokeServiceKey(ctx context.Context, tenantID, keyID string) (out Credential, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		out, err = disableOwned(ctx, tx, KindService, tenantID, keyID, "Key not found")
		return err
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
	days, err := s.expiry(KindPersonal, in.ExpiresInDays)
	if err != nil {
		return Created{}, err
	}
	meta, err := MetadataJSON(PersonalMetadata{OrganizationID: c.TenantID})
	if err != nil {
		return Created{}, err
	}
	return s.mint(ctx, KindPersonal, c.UserID, in.Name, days, meta)
}

// RevokePersonalToken revokes a personal token of the user; NOT_FOUND for the token of another user.
func (s *Service) RevokePersonalToken(ctx context.Context, userID, keyID string) (out Credential, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		out, err = disableOwned(ctx, tx, KindPersonal, userID, keyID, "Token not found")
		return err
	})
	return out, err
}

func (s *Service) expiry(kind Kind, requested *int) (int, error) {
	days, msg := ResolveExpiryDays(kind, requested, s.maxServiceDays)
	if msg != "" {
		return 0, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"expiresInDays"}, Message: msg}})
	}
	return days, nil
}

// mint generates a secret, stores its hash as the api-key plugin does and returns the row with the secret.
func (s *Service) mint(ctx context.Context, kind Kind, referenceID, name string, days int, metadata string) (Created, error) {
	s.sweepExpired(ctx)
	secret, err := randomString(secretLength, secretAlphabet)
	if err != nil {
		return Created{}, err
	}
	id, err := randomString(idLength, idAlphabet)
	if err != nil {
		return Created{}, err
	}
	prefix := prefixes[kind]
	secret = prefix + secret
	now := s.now()
	key := newKey{
		ID: id, Kind: kind, Name: name, ReferenceID: referenceID, Prefix: prefix,
		Start:   secret[:len(prefix)+startLength],
		KeyHash: HashSecret(secret), ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour), Now: now, Metadata: metadata,
	}
	var row Credential
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		row, err = insert(ctx, tx, key)
		return err
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Credential: row, Secret: secret}, nil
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

// HashSecret is the stored form of a secret: SHA-256, base64url without padding.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// randomString returns n characters of alphabet, drawn uniformly from the system random source.
func randomString(n int, alphabet string) (string, error) {
	out := make([]byte, n)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", fmt.Errorf("random source: %w", err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}

// read runs fn in a read-only transaction outside any tenant (the apikey table has no policy).
func (s *Service) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, true, fn)
}

// write runs fn in a read-write transaction outside any tenant.
func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, false, fn)
}
