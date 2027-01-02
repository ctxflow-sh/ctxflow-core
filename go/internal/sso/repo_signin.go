package sso

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// OrganizationForEmail is the organization whose verified domain covers the email; found is false when none does.
func OrganizationForEmail(ctx context.Context, pool *db.Pool, email string) (org license.Organization, found bool, err error) {
	domain, ok := emailDomain(email)
	if !ok {
		return org, false, nil
	}
	err = db.WithoutTenant(ctx, pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		row, err := New(db.Q(tx)).OrganizationOfDomains(ctx, coveringDomains(domain))
		tenantID, ok, err := lookup.Found(row, err, "find sso domain")
		org, found = license.OrganizationOf(tenantID), ok
		return err
	})
	return org, found, err
}

// Covers reports whether a verified domain of the organization covers the email.
func Covers(ctx context.Context, tx db.Unscoped, tenantID, email string) (bool, error) {
	domain, ok := emailDomain(email)
	if !ok {
		return false, nil
	}
	covered, err := New(db.Q(tx)).OrganizationCovers(ctx, OrganizationCoversParams{TenantID: tenantID, Domains: coveringDomains(domain)})
	if err != nil {
		return false, fmt.Errorf("check sso domain: %w", err)
	}
	return covered, nil
}

// HasVerifiedDomain reports whether some organization of the instance verified a domain.
func HasVerifiedDomain(ctx context.Context, pool *db.Pool) (has bool, err error) {
	err = db.WithoutTenant(ctx, pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error {
		has, err = New(db.Q(tx)).AnyVerifiedDomain(ctx)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("check sso domains: %w", err)
	}
	return has, nil
}

// SignInConnection is the connection that signs the members of an organization in; found is false when the
// organization was deleted or has no enabled connection.
func SignInConnection(ctx context.Context, pool *db.Pool, org license.Organization) (connection SsoConnection, found bool, err error) {
	tenantID := org.ID()
	err = db.WithTenant(ctx, pool, tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		live, err := New(db.Q(tx)).OrganizationLive(ctx, tenantID)
		live, _, err = lookup.Found(live, err, "find organization")
		if err != nil || !live {
			return err
		}
		connection, found, err = findConnection(ctx, tx)
		found = found && connection.Enabled
		return err
	})
	return connection, found, err
}
