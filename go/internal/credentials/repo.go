// Package credentials manages the programmatic credentials of the API: the service keys of an
// organization (CI) and the personal access tokens of a user (scripts). It writes the rows of the
// better-auth api-key plugin in the format the plugin stores, so the TypeScript and the Go server
// can share one database; checking a key on a request is the auth module.
package credentials

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Credential is a stored credential as the repo reads it; it never carries the hash of the secret.
type Credential struct {
	ID          string
	Name        *string
	Start       *string
	ReferenceID string
	Enabled     bool
	ExpiresAt   *time.Time
	LastRequest *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Metadata is JSON text.
	Metadata *string
}

// newKey is what stores a credential.
type newKey struct {
	ID          string
	Kind        Kind
	Name        string
	ReferenceID string
	Prefix      string
	Start       string
	KeyHash     string
	ExpiresAt   time.Time
	Now         time.Time
	Metadata    string
}

// listOwned returns the credentials of kind owned by referenceID, newest first.
func listOwned(ctx context.Context, tx db.Unscoped, kind Kind, referenceID string) ([]Credential, error) {
	rows, err := New(db.Q(tx)).ListOwnedKeys(ctx, ListOwnedKeysParams{ConfigID: string(kind), ReferenceID: referenceID})
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	out := make([]Credential, len(rows))
	for i, r := range rows {
		out[i] = Credential(r)
	}
	return out, nil
}

// disableOwned disables a credential and returns it, or a NOT_FOUND domain error when referenceID owns none with that id.
func disableOwned(ctx context.Context, tx db.Unscoped, kind Kind, referenceID, id, notFound string) (Credential, error) {
	row, err := New(db.Q(tx)).DisableOwnedKey(ctx, DisableOwnedKeyParams{ConfigID: string(kind), ReferenceID: referenceID, ID: id})
	if errors.Is(err, db.ErrNoRows) {
		return Credential{}, apierr.NewNotFound(notFound)
	}
	if err != nil {
		return Credential{}, fmt.Errorf("revoke credential: %w", err)
	}
	return Credential(row), nil
}

// insert stores a new credential and returns its row.
func insert(ctx context.Context, tx db.Unscoped, k newKey) (Credential, error) {
	row, err := New(db.Q(tx)).InsertKey(ctx, InsertKeyParams{
		ID:          k.ID,
		ConfigID:    string(k.Kind),
		Name:        &k.Name,
		Start:       &k.Start,
		ReferenceID: k.ReferenceID,
		Prefix:      &k.Prefix,
		KeyHash:     k.KeyHash,
		ExpiresAt:   &k.ExpiresAt,
		Now:         k.Now,
		Metadata:    &k.Metadata,
	})
	if err != nil {
		return Credential{}, fmt.Errorf("insert credential: %w", err)
	}
	return Credential(row), nil
}

// deleteExpired removes every credential whose expiry has passed.
func deleteExpired(ctx context.Context, tx db.Unscoped) error {
	if err := New(db.Q(tx)).DeleteExpiredKeys(ctx); err != nil {
		return fmt.Errorf("delete expired credentials: %w", err)
	}
	return nil
}

// assertProject returns a NOT_FOUND domain error unless the tenant has the project.
func assertProject(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	_, err := New(db.Q(tx)).ProjectExists(ctx, ProjectExistsParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return apierr.NewNotFound("Project not found")
	}
	if err != nil {
		return fmt.Errorf("find project: %w", err)
	}
	return nil
}

// deleteOwned removes a credential of kind owned by referenceID; no error when it is gone.
func deleteOwned(ctx context.Context, tx db.Unscoped, kind Kind, referenceID, id string) error {
	if err := New(db.Q(tx)).DeleteOwnedKey(ctx, DeleteOwnedKeyParams{ConfigID: string(kind), ReferenceID: referenceID, ID: id}); err != nil {
		return fmt.Errorf("delete credential: %w", err)
	}
	return nil
}
