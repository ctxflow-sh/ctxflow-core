package envkeys

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Service holds the use cases of the ingest keys of an environment.
type Service struct {
	pool  *db.Pool
	trail audit.Source
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, trail audit.Source) *Service {
	return &Service{pool: pool, trail: trail}
}

// Created is a new key and its secret: the only time the secret exists outside the caller.
type Created struct {
	Key    Key
	Secret string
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
	return secret, prefix, secretbox.SHA256Hex(secret), nil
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
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Created{}, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		if err := assertEnvironment(ctx, tx, sc); err != nil {
			return err
		}
		if out, err = insertWithSecret(ctx, tx, sc, name, c.ActorUserID()); err != nil {
			return err
		}
		e := keyEvent(audit.IngestKeyCreated, sc, out.Key.ID, out.Key.Name)
		e.After, e.Secrets = fieldsOf(out.Key), []audit.Secret{audit.SecretSet(secretField)}
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Revoke revokes an active key: it stops resolving at once. NOT_FOUND when there is none.
func (s *Service) Revoke(ctx context.Context, c tenant.Context, projectID, environmentID, keyID string) (out Key, err error) {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Key{}, err
	}
	sc := scope{c.TenantID, projectID, environmentID}
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		if out, err = markRevoked(ctx, tx, sc, keyID); err != nil {
			return err
		}
		e := keyEvent(audit.IngestKeyRevoked, sc, out.ID, out.Name)
		e.Before = fieldsOf(out)
		return rec.Record(ctx, tx, e)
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
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Created{}, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		if err := lockRotating(ctx, tx, sc, keyID); err != nil {
			return err
		}
		old, err := keyName(ctx, tx, sc, keyID)
		if err != nil {
			return err
		}
		if out, err = insertWithSecret(ctx, tx, sc, name, c.ActorUserID()); err != nil {
			return err
		}
		if err := chainKeys(ctx, tx, sc, keyID, out.Key.ID); err != nil {
			return err
		}
		// The target is the key that was rotated; the new id, name and prefix are the change.
		e := keyEvent(audit.IngestKeyRotated, sc, keyID, old.Name)
		e.Before, e.After, e.Secrets = old, fieldsOf(out.Key), []audit.Secret{audit.SecretReplaced(secretField)}
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// secretField names the secret of a key in the audit trail.
const secretField = "secret"

// fieldsOf is what the audit trail holds of a key.
func fieldsOf(k Key) audit.KeyFields {
	return audit.KeyFields{ID: k.ID, Name: k.Name, Prefix: k.Prefix}
}

func keyEvent(action audit.Action, sc scope, id, name string) audit.Event {
	return audit.Event{Action: action, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, TargetID: id, TargetLabel: name}
}

// Delete removes a key that was never handed out, only to undo a creation whose next step failed; no error when it is
// gone. A key in use is revoked (Revoke), not deleted.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, environmentID, keyID string) error {
	return db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		return removeKey(ctx, tx, scope{c.TenantID, projectID, environmentID}, keyID)
	})
}
