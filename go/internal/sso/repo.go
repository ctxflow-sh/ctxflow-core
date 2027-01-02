package sso

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// findConnection returns the connection of the organization; found is false when it has none.
func findConnection(ctx context.Context, tx db.TenantTx) (SsoConnection, bool, error) {
	row, err := New(db.Q(tx)).GetConnection(ctx, tx.TenantID())
	return lookup.Found(row, err, "get sso connection")
}

// saveConnection writes the connection with its secret.
func saveConnection(ctx context.Context, tx db.TenantTx, p UpsertConnectionParams) (SsoConnection, error) {
	row, err := New(db.Q(tx)).UpsertConnection(ctx, p)
	if err != nil {
		return SsoConnection{}, fmt.Errorf("write sso connection: %w", err)
	}
	return row, nil
}

// updateConnection changes the connection and keeps its secret; found is false when there is none with that issuer and
// client id.
func updateConnection(ctx context.Context, tx db.TenantTx, p UpdateConnectionKeepSecretParams) (SsoConnection, bool, error) {
	row, err := New(db.Q(tx)).UpdateConnectionKeepSecret(ctx, p)
	return lookup.Found(row, err, "update sso connection")
}

// removeConnection deletes the connection; NOT_FOUND when there is none.
func removeConnection(ctx context.Context, tx db.TenantTx) error {
	n, err := New(db.Q(tx)).DeleteConnection(ctx, tx.TenantID())
	return lookup.Affected(n, err, "delete sso connection", apierr.NewNotFound(connectionNotFoundMessage))
}

// domainsOf returns the domains of the organization, oldest first.
func domainsOf(ctx context.Context, tx db.TenantTx) ([]SsoDomain, error) {
	rows, err := New(db.Q(tx)).ListDomains(ctx, tx.TenantID())
	if err != nil {
		return nil, fmt.Errorf("list sso domains: %w", err)
	}
	return rows, nil
}

// findDomain returns one domain of the organization, or NOT_FOUND.
func findDomain(ctx context.Context, tx db.TenantTx, domain string) (SsoDomain, error) {
	row, err := New(db.Q(tx)).GetDomain(ctx, GetDomainParams{TenantID: tx.TenantID(), Domain: domain})
	return lookup.Or(row, err, "get sso domain", apierr.NewNotFound(domainNotFoundMessage))
}

// verifiedElsewhere reports whether another organization has verified the domain, a parent of it or a subdomain.
func verifiedElsewhere(ctx context.Context, tx db.TenantTx, domain string) (bool, error) {
	taken, err := New(db.Q(tx)).DomainVerifiedElsewhere(ctx, DomainVerifiedElsewhereParams{TenantID: tx.TenantID(), Domain: domain})
	if err != nil {
		return false, fmt.Errorf("check sso domain: %w", err)
	}
	return taken, nil
}

// lockDomainTree holds, until the transaction ends, every other verification under the same last two labels, where all
// parents and subdomains of a domain are: two organizations cannot both verify overlapping domains.
func lockDomainTree(ctx context.Context, tx db.TenantTx, domain string) error {
	if err := New(db.Q(tx)).LockDomains(ctx, "sso-domain-tree:"+lastLabels(domain)); err != nil {
		return fmt.Errorf("lock sso domain tree: %w", err)
	}
	return nil
}

// createDomain adds a pending domain. It refuses one the organization has (CONFLICT) and a domain over the limit.
func createDomain(ctx context.Context, tx db.TenantTx, domain, token string) (SsoDomain, error) {
	q := New(db.Q(tx))
	if err := q.LockDomains(ctx, "sso-domains:"+tx.TenantID()); err != nil {
		return SsoDomain{}, fmt.Errorf("lock sso domains: %w", err)
	}
	count, err := q.CountDomains(ctx, tx.TenantID())
	if err != nil {
		return SsoDomain{}, fmt.Errorf("count sso domains: %w", err)
	}
	row, err := q.InsertDomain(ctx, InsertDomainParams{TenantID: tx.TenantID(), Domain: domain, VerificationToken: token})
	if _, duplicate := db.UniqueViolation(err); duplicate {
		return SsoDomain{}, apierr.NewConflict(domainExistsMessage)
	}
	if err != nil {
		return SsoDomain{}, fmt.Errorf("insert sso domain: %w", err)
	}
	if count >= maxDomains {
		return SsoDomain{}, apierr.NewConflict(tooManyDomainsMessage) // the transaction rolls the insert back
	}
	return row, nil
}

// markVerified marks verified the pending domain that still has the token; else SSO_DOMAIN_NOT_VERIFIED. A domain that
// another organization verified is SSO_DOMAIN_TAKEN.
func markVerified(ctx context.Context, tx db.TenantTx, domain, token string) (SsoDomain, error) {
	row, err := New(db.Q(tx)).VerifyDomain(ctx, VerifyDomainParams{TenantID: tx.TenantID(), Domain: domain, VerificationToken: token})
	if _, duplicate := db.UniqueViolation(err); duplicate {
		return SsoDomain{}, apierr.New(apierr.SSODomainTaken, "")
	}
	return lookup.Or(row, err, "verify sso domain", apierr.New(apierr.SSODomainNotVerified, ""))
}

// removeDomain deletes a domain; NOT_FOUND when the organization has no such domain.
func removeDomain(ctx context.Context, tx db.TenantTx, domain string) error {
	n, err := New(db.Q(tx)).DeleteDomain(ctx, DeleteDomainParams{TenantID: tx.TenantID(), Domain: domain})
	return lookup.Affected(n, err, "delete sso domain", apierr.NewNotFound(domainNotFoundMessage))
}
