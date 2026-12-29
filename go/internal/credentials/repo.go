// Package credentials manages the programmatic credentials of the API: the service keys of an
// organization (CI) and the personal access tokens of a user (scripts). It writes the rows of the
// api key table in its stored format, so existing
// keys stay valid; checking a key on a request is the auth module.
package credentials

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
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
	return slicesx.Map(rows, func(r ListOwnedKeysRow) Credential { return Credential(r) }), nil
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
func insert(ctx context.Context, tx db.Unscoped, key newKey) (Credential, error) {
	row, err := New(db.Q(tx)).InsertKey(ctx, InsertKeyParams{
		ID:          key.ID,
		ConfigID:    string(key.Kind),
		Name:        &key.Name,
		Start:       &key.Start,
		ReferenceID: key.ReferenceID,
		Prefix:      &key.Prefix,
		KeyHash:     key.KeyHash,
		ExpiresAt:   &key.ExpiresAt,
		Now:         key.Now,
		Metadata:    &key.Metadata,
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

// organizationByID returns the organization, or an UNAUTHORIZED domain error when it is gone.
func organizationByID(ctx context.Context, tx db.Unscoped, id string) (Organization, error) {
	name, err := New(db.Q(tx)).FindOrganizationName(ctx, id)
	if err != nil {
		return Organization{}, goneCredential(err, "find organization")
	}
	return Organization{ID: id, Name: name}, nil
}

// userByID returns the user, or an UNAUTHORIZED domain error when they are gone.
func userByID(ctx context.Context, tx db.Unscoped, id string) (User, error) {
	row, err := New(db.Q(tx)).FindUser(ctx, id)
	if err != nil {
		return User{}, goneCredential(err, "find user")
	}
	return User(row), nil
}

// ownedKey returns the name and expiry of the key of kind owned by referenceID, or an UNAUTHORIZED domain error
// when it is gone.
func ownedKey(ctx context.Context, tx db.Unscoped, kind Kind, referenceID, id string) (FindOwnedKeyRow, error) {
	row, err := New(db.Q(tx)).FindOwnedKey(ctx, FindOwnedKeyParams{ConfigID: string(kind), ReferenceID: referenceID, ID: id})
	if err != nil {
		return FindOwnedKeyRow{}, goneCredential(err, "find credential")
	}
	return row, nil
}

// clientName returns the name of the OAuth client, nil when it has none.
func clientName(ctx context.Context, tx db.Unscoped, clientID string) (*string, error) {
	name, err := New(db.Q(tx)).FindOAuthClientName(ctx, clientID)
	if err != nil {
		return nil, goneCredential(err, "find client")
	}
	return name, nil
}

// projectByID returns the project of the tenant, or a FORBIDDEN domain error when it no longer exists.
func projectByID(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (Project, error) {
	name, err := New(db.Q(tx)).FindProjectName(ctx, FindProjectNameParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return Project{}, apierr.NewForbidden("The project of this key no longer exists")
	}
	if err != nil {
		return Project{}, fmt.Errorf("find project: %w", err)
	}
	return Project{ID: projectID, Name: name}, nil
}

// goneCredential is UNAUTHORIZED when a row behind the credential was removed after it was checked.
func goneCredential(err error, doing string) error {
	if errors.Is(err, db.ErrNoRows) {
		return apierr.NewUnauthorized()
	}
	return fmt.Errorf("%s: %w", doing, err)
}
