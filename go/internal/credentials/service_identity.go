package credentials

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// IdentityType is what proved a request.
type IdentityType string

// The types of identity.
const (
	IdentityServiceKey    IdentityType = "service_key"
	IdentityPersonalToken IdentityType = "personal_token"
	IdentityOAuth         IdentityType = "oauth"
	IdentitySession       IdentityType = "session"
)

// Authenticated is what the credential check established about a request: every value comes from the credential.
type Authenticated struct {
	Type IdentityType
	// CredentialID is the id of the key or the OAuth client id; empty for a session.
	CredentialID string
	// UserID is the user the credential stands for; empty for a service key.
	UserID   string
	TenantID string
	// ProjectID is the only project of a key limited to one.
	ProjectID string
	// ExpiresAt is the expiry of an OAuth access token; zero for any other type.
	ExpiresAt time.Time
}

// Organization names an organization.
type Organization struct{ ID, Name string }

// User names a user.
type User struct{ ID, Name, Email string }

// Project names a project.
type Project struct{ ID, Name string }

// Identity is who an authenticated credential stands for; it never carries a secret or its hash.
type Identity struct {
	// Name is the name of the key or of the OAuth client; nil for a session.
	Name *string
	// ExpiresAt is the expiry of a key or of an OAuth access token; nil for a key that never expires and for a session.
	ExpiresAt    *time.Time
	Organization Organization
	// User is nil for a service key.
	User *User
	// Project is set for a key limited to one project.
	Project *Project
}

// Identify returns who the authenticated credential stands for.
func (s *Service) Identify(ctx context.Context, a Authenticated) (Identity, error) {
	var out Identity
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		out, err = accountIdentity(ctx, tx, a)
		return err
	})
	if err != nil || a.ProjectID == "" {
		return out, err
	}
	err = db.WithTenant(ctx, s.pool, a.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		project, err := projectByID(ctx, tx, a.TenantID, a.ProjectID)
		out.Project = &project
		return err
	})
	return out, err
}

// accountIdentity is the part of the identity that the account tables hold, which have no tenant policy.
func accountIdentity(ctx context.Context, tx db.Unscoped, a Authenticated) (Identity, error) {
	var out Identity
	var err error
	if out.Organization, err = organizationByID(ctx, tx, a.TenantID); err != nil {
		return out, err
	}
	if a.UserID != "" {
		user, err := userByID(ctx, tx, a.UserID)
		if err != nil {
			return out, err
		}
		out.User = &user
	}
	switch a.Type {
	case IdentityServiceKey:
		err = describeKey(ctx, tx, &out, KindService, a.TenantID, a.CredentialID)
	case IdentityPersonalToken:
		err = describeKey(ctx, tx, &out, KindPersonal, a.UserID, a.CredentialID)
	case IdentityOAuth:
		out.ExpiresAt = &a.ExpiresAt
		out.Name, err = clientName(ctx, tx, a.CredentialID)
	case IdentitySession:
	}
	return out, err
}

func describeKey(ctx context.Context, tx db.Unscoped, out *Identity, kind Kind, referenceID, id string) error {
	key, err := ownedKey(ctx, tx, kind, referenceID, id)
	out.Name, out.ExpiresAt = key.Name, key.ExpiresAt
	return err
}
