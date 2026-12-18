package envkeys

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Service holds the use cases of the ingest keys of an environment.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool}
}

// Created is a new key and its secret: the only time the secret exists outside the caller.
type Created struct {
	Key    Key
	Secret string
}

// inProject is the transaction of a use case on one project of the caller's tenant.
func inProject(c tenant.Context, projectID string) db.Options {
	return db.Options{ProjectID: projectID, LimitProjectID: c.ProjectID}
}

// List returns the keys of an environment of the project, newest first; NOT_FOUND when the environment is another
// project's.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID, environmentID string) (out []Key, err error) {
	err = db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, environmentID, db.EnvironmentOptions{},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			// A live environment of another project is a 404 too.
			if env.ProjectID != projectID {
				return apierr.NewNotFound(environmentNotFound)
			}
			out, err = readKeys(ctx, tx, scope{c.TenantID, projectID, environmentID})
			return err
		})
	return out, err
}

// newSecret makes a secret and its stored parts. The secret is never persisted.
func newSecret() (secret, prefix, hash string, err error) {
	head, tail := make([]byte, 4), make([]byte, 32)
	if _, err = rand.Read(head); err != nil {
		return "", "", "", fmt.Errorf("random key: %w", err)
	}
	if _, err = rand.Read(tail); err != nil {
		return "", "", "", fmt.Errorf("random key: %w", err)
	}
	prefix = prefixOf(hex.EncodeToString(head))
	secret = secretOf(prefix, base64.RawURLEncoding.EncodeToString(tail))
	return secret, prefix, hashSecret(secret), nil
}

// insertWithSecret inserts a key with a fresh secret in the caller's transaction.
func insertWithSecret(ctx context.Context, tx db.TenantTx, sc scope, name string, createdBy *string) (Created, error) {
	secret, prefix, hash, err := newSecret()
	if err != nil {
		return Created{}, err
	}
	key, err := storeKey(ctx, tx, sc, uuid.NewString(), name, createdBy, prefix, hash)
	if err != nil {
		return Created{}, err
	}
	return Created{Key: key, Secret: secret}, nil
}

// Create makes a key for an environment of the project; NOT_FOUND when there is none.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID, environmentID, name string) (out Created, err error) {
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Created{}, err
	}
	sc := scope{c.TenantID, projectID, environmentID}
	err = db.WithTenant(ctx, s.pool, c.TenantID, inProject(c, projectID), func(ctx context.Context, tx db.TenantTx) error {
		if err := assertEnvironment(ctx, tx, sc); err != nil {
			return err
		}
		out, err = insertWithSecret(ctx, tx, sc, name, c.ActorUserID())
		return err
	})
	return out, err
}

// Revoke revokes an active key: it stops resolving at once. NOT_FOUND when there is none.
func (s *Service) Revoke(ctx context.Context, c tenant.Context, projectID, environmentID, keyID string) (out Key, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, inProject(c, projectID), func(ctx context.Context, tx db.TenantTx) error {
		out, err = markRevoked(ctx, tx, scope{c.TenantID, projectID, environmentID}, keyID)
		return err
	})
	return out, err
}

// Rotate makes a key that replaces keyID; the old key is locked, and must be neither revoked nor replaced (CONFLICT).
// The old key keeps working until it is revoked.
func (s *Service) Rotate(ctx context.Context, c tenant.Context, projectID, environmentID, keyID, name string) (out Created, err error) {
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Created{}, err
	}
	sc := scope{c.TenantID, projectID, environmentID}
	err = db.WithTenant(ctx, s.pool, c.TenantID, inProject(c, projectID), func(ctx context.Context, tx db.TenantTx) error {
		if err := lockRotating(ctx, tx, sc, keyID); err != nil {
			return err
		}
		out, err = insertWithSecret(ctx, tx, sc, name, c.ActorUserID())
		if err != nil {
			return err
		}
		return chainKeys(ctx, tx, sc, keyID, out.Key.ID)
	})
	return out, err
}

// Delete removes a key that was never handed out, only to undo a creation whose next step failed; no error when it is
// gone. A key in use is revoked (Revoke), not deleted.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, environmentID, keyID string) error {
	return db.WithTenant(ctx, s.pool, c.TenantID, inProject(c, projectID), func(ctx context.Context, tx db.TenantTx) error {
		return removeKey(ctx, tx, scope{c.TenantID, projectID, environmentID}, keyID)
	})
}
