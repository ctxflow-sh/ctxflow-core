// Package envkeys is the management of the ingest keys (`ctx_...`) of an environment: list, create, revoke and rotate.
// Resolving a key on ingest is another module. Only the hash of a key is stored.
package envkeys

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// scope is the environment a key belongs to: every query of a key is narrowed by all three ids.
type scope struct {
	tenantID      string
	projectID     string
	environmentID string
}

const environmentNotFound = "Environment not found"

// readKeys lists the keys of an environment, newest first.
func readKeys(ctx context.Context, tx db.TenantTx, sc scope) ([]Key, error) {
	rows, err := New(db.Q(tx)).ListKeys(ctx, ListKeysParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID})
	if err != nil {
		return nil, fmt.Errorf("list keys: %w", err)
	}
	return slicesx.Map(rows, func(r ListKeysRow) Key { return Key(r) }), nil
}

// assertEnvironment is NOT_FOUND unless the project has a live environment with that id.
func assertEnvironment(ctx context.Context, tx db.TenantTx, sc scope) error {
	found, err := New(db.Q(tx)).EnvironmentExists(ctx, EnvironmentExistsParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID})
	if err != nil {
		return fmt.Errorf("find environment: %w", err)
	}
	if !found {
		return apierr.NewNotFound(environmentNotFound)
	}
	return nil
}

// storeKey inserts a key; only its hash is stored.
func storeKey(ctx context.Context, tx db.TenantTx, sc scope, id, name string, createdBy *string, prefix, hash string) (Key, error) {
	row, err := New(db.Q(tx)).InsertKey(ctx, InsertKeyParams{
		ID: id, TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, Name: name, CreatedBy: createdBy,
		Prefix: prefix, Hash: hash,
	})
	if err != nil {
		return Key{}, fmt.Errorf("insert key: %w", err)
	}
	return Key(row), nil
}

// markRevoked revokes an active key and unlinks the live keys that it replaced; NOT_FOUND when there is no active key
// with that id in the environment.
func markRevoked(ctx context.Context, tx db.TenantTx, sc scope, keyID string) (Key, error) {
	q := New(db.Q(tx))
	row, err := q.RevokeKey(ctx, RevokeKeyParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ID: keyID})
	row, err = lookup.Or(row, err, "revoke key", apierr.NewNotFound("Active API key not found"))
	if err != nil {
		return Key{}, err
	}
	err = q.UnlinkReplaced(ctx, UnlinkReplacedParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ReplacedByID: &keyID,
	})
	if err != nil {
		return Key{}, fmt.Errorf("unlink replaced keys: %w", err)
	}
	return Key(row), nil
}

// lockRotating locks a key and says whether it can still be rotated: neither revoked nor replaced. NOT_FOUND when
// there is no such key; CONFLICT when it cannot be rotated.
func lockRotating(ctx context.Context, tx db.TenantTx, sc scope, keyID string) error {
	row, err := New(db.Q(tx)).LockForRotation(ctx, LockForRotationParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ID: keyID,
	})
	row, err = lookup.Or(row, err, "lock key", apierr.NewNotFound("API key not found"))
	if err != nil {
		return err
	}
	if row.RevokedAt != nil || row.ReplacedByID != nil {
		return apierr.NewConflict("API key already revoked or replaced")
	}
	return nil
}

// chainKeys links an unreplaced key to its replacement.
func chainKeys(ctx context.Context, tx db.TenantTx, sc scope, keyID, replacedByID string) error {
	err := New(db.Q(tx)).LinkReplacement(ctx, LinkReplacementParams{
		TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ID: keyID, ReplacedByID: &replacedByID,
	})
	if err != nil {
		return fmt.Errorf("link replacement: %w", err)
	}
	return nil
}

// removeKey deletes a key of the environment; no error when it is gone.
func removeKey(ctx context.Context, tx db.TenantTx, sc scope, keyID string) error {
	err := New(db.Q(tx)).DeleteKey(ctx, DeleteKeyParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ID: keyID})
	if err != nil {
		return fmt.Errorf("delete key: %w", err)
	}
	return nil
}

// keyName is what names a key in the audit trail: its id, name and public prefix; NOT_FOUND when there is none.
func keyName(ctx context.Context, tx db.TenantTx, sc scope, keyID string) (audit.KeyFields, error) {
	row, err := New(db.Q(tx)).GetKeyName(ctx, GetKeyNameParams{TenantID: sc.tenantID, ProjectID: sc.projectID, EnvironmentID: sc.environmentID, ID: keyID})
	row, err = lookup.Or(row, err, "get key name", apierr.NewNotFound("API key not found"))
	return audit.KeyFields{ID: keyID, Name: row.Name, Prefix: row.Prefix}, err
}
