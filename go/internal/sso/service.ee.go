// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package sso

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/oidcdiscovery"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

const (
	// callbackPath is where the identity provider sends the browser back, under the public URL of the app.
	callbackPath = "/api/auth/sso/callback"
	// lookupTimeout is how long a domain check waits for DNS.
	lookupTimeout = 10 * time.Second
)

// TXTResolver reads the TXT records of a DNS name.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Config is what the server settings say about single sign-on.
type Config struct {
	// AuthSecret seals the stored client secrets.
	AuthSecret string
	// BaseURL is the public URL of the app.
	BaseURL string
	// PrivateIDP lets an identity provider be on a private or loopback address.
	PrivateIDP bool
	// TrustedIPHeader names the header that carries the client address, which a session records.
	TrustedIPHeader string
}

// Service holds the use cases of the single sign-on configuration.
type Service struct {
	pool     *db.Pool
	cfg      Config
	resolver TXTResolver
	logger   *slog.Logger
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, cfg Config, resolver TXTResolver, logger *slog.Logger) *Service {
	return &Service{pool: pool, cfg: cfg, resolver: resolver, logger: logger}
}

// RedirectURI is the callback URL that the administrator registers in the identity provider.
func (s *Service) RedirectURI() string { return s.cfg.BaseURL + callbackPath }

func (s *Service) inTenant(ctx context.Context, tenantID string, fn func(ctx context.Context, tx db.TenantTx) error) error {
	return db.WithTenant(ctx, s.pool, tenantID, db.Options{}, fn)
}

// Settings is the single sign-on configuration of an organization; Connection is nil when it has none.
type Settings struct {
	Connection *SsoConnection
	Domains    []SsoDomain
}

// Settings returns the configuration of the organization.
func (s *Service) Settings(ctx context.Context, tenantID string) (out Settings, err error) {
	err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		connection, found, err := findConnection(ctx, tx)
		if err != nil {
			return err
		}
		if found {
			out.Connection = &connection
		}
		out.Domains, err = domainsOf(ctx, tx)
		return err
	})
	return out, err
}

// ConnectionInput is the connection to store. A nil ClientSecret keeps the stored one, which only the same issuer and
// client id may do.
type ConnectionInput struct {
	Issuer, ClientID string
	ClientSecret     *string
	DefaultRole      string
	Enabled          bool
}

// clean validates the values of a connection.
func (in ConnectionInput) clean() (ConnectionInput, error) {
	issuer, err := oidcdiscovery.ParseIssuer(in.Issuer, plainHTTPIssuer)
	if err != nil {
		return in, apierr.NewInvalid(issuerInvalid, fieldIssuer)
	}
	in.Issuer = issuer
	in.ClientID = strings.TrimSpace(in.ClientID)
	if err := checkValue(in.ClientID, fieldClientID); err != nil {
		return in, err
	}
	if in.ClientSecret != nil {
		// The secret is stored as it is typed: a space may be part of it.
		if err := checkValue(*in.ClientSecret, fieldClientSecret); err != nil {
			return in, err
		}
	}
	return in, nil
}

// PutConnection creates or replaces the connection of the organization, after it has read the discovery document of
// the issuer. The issuer is stored as that document writes it.
func (s *Service) PutConnection(ctx context.Context, tenantID string, in ConnectionInput) (SsoConnection, error) {
	in, err := in.clean()
	if err != nil {
		return SsoConnection{}, err
	}
	if in.ClientSecret == nil {
		if err := s.requireStoredSecret(ctx, tenantID, in); err != nil {
			return SsoConnection{}, err
		}
	}
	// Outside a transaction: the provider may be slow.
	document, err := oidcdiscovery.Fetch(ctx, in.Issuer, s.cfg.PrivateIDP, plainHTTPIssuer)
	if err != nil {
		s.logger.Info("sso discovery failed", "tenant", tenantID, "error", err.Error())
		return SsoConnection{}, apierr.New(apierr.SSODiscoveryFailed, "")
	}
	in.Issuer = document.Issuer
	return s.storeConnection(ctx, tenantID, in)
}

func secretMissing() error { return apierr.NewInvalid(secretRequired, fieldClientSecret) }

// requireStoredSecret refuses a change without secret when no stored one is of this issuer and client id, so a stored
// secret is never sent to another provider or client.
func (s *Service) requireStoredSecret(ctx context.Context, tenantID string, in ConnectionInput) error {
	return s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		row, found, err := findConnection(ctx, tx)
		if err == nil && (!found || strings.TrimRight(row.Issuer, "/") != in.Issuer || row.ClientID != in.ClientID) {
			err = secretMissing()
		}
		return err
	})
}

func (s *Service) storeConnection(ctx context.Context, tenantID string, in ConnectionInput) (out SsoConnection, err error) {
	if in.ClientSecret == nil {
		err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
			row, found, err := updateConnection(ctx, tx, UpdateConnectionKeepSecretParams{
				TenantID: tenantID, Issuer: in.Issuer, ClientID: in.ClientID, DefaultRole: in.DefaultRole, Enabled: in.Enabled,
			})
			if err == nil && !found {
				err = secretMissing()
			}
			out = row
			return err
		})
		return out, err
	}
	sealed, err := secretbox.Encrypt(*in.ClientSecret, s.cfg.AuthSecret)
	if err != nil {
		return out, fmt.Errorf("seal client secret: %w", err)
	}
	err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		out, err = saveConnection(ctx, tx, UpsertConnectionParams{
			TenantID: tenantID, Issuer: in.Issuer, ClientID: in.ClientID, ClientSecretSealed: sealed,
			ClientSecretLast4: secretbox.Hint(*in.ClientSecret), DefaultRole: in.DefaultRole, Enabled: in.Enabled,
		})
		return err
	})
	return out, err
}

// DeleteConnection removes the connection and its secret.
func (s *Service) DeleteConnection(ctx context.Context, tenantID string) error {
	return s.inTenant(ctx, tenantID, removeConnection)
}

// AddDomain adds a pending domain to the organization.
func (s *Service) AddDomain(ctx context.Context, tenantID, raw string) (out SsoDomain, err error) {
	domain, ok := normalizeDomain(raw)
	if !ok || isPublicDomain(domain) {
		return out, apierr.New(apierr.SSODomainNotAllowed, "")
	}
	token, err := randx.String(tokenLength, randx.Alphanumeric)
	if err != nil {
		return out, err
	}
	err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		if err := refuseTaken(ctx, tx, domain); err != nil {
			return err
		}
		out, err = createDomain(ctx, tx, domain, token)
		return err
	})
	return out, err
}

func refuseTaken(ctx context.Context, tx db.TenantTx, domain string) error {
	taken, err := verifiedElsewhere(ctx, tx, domain)
	if err == nil && taken {
		err = apierr.New(apierr.SSODomainTaken, "")
	}
	return err
}

// storedDomain is the stored form of a domain of a path; NOT_FOUND for a text that cannot be one.
func storedDomain(raw string) (string, error) {
	domain, ok := normalizeDomain(raw)
	if !ok {
		return "", apierr.NewNotFound(domainNotFoundMessage)
	}
	return domain, nil
}

// VerifyDomain marks the domain verified when DNS holds its verification record. A verified domain stays as it is.
func (s *Service) VerifyDomain(ctx context.Context, tenantID, raw string) (SsoDomain, error) {
	domain, err := storedDomain(raw)
	if err != nil {
		return SsoDomain{}, err
	}
	var row SsoDomain
	err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		if row, err = findDomain(ctx, tx, domain); err != nil || row.VerifiedAt != nil {
			return err
		}
		return refuseTaken(ctx, tx, domain)
	})
	if err != nil || row.VerifiedAt != nil {
		return row, err
	}
	// Outside a transaction: DNS may be slow.
	if err := s.checkRecord(ctx, row); err != nil {
		return SsoDomain{}, err
	}
	err = s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		row, err = verifyChecked(ctx, tx, row)
		return err
	})
	return row, err
}

// verifyChecked marks verified the domain whose record DNS holds. One that was verified meanwhile is returned as it is;
// one removed and added again has a token that was not checked (SSO_DOMAIN_NOT_VERIFIED).
func verifyChecked(ctx context.Context, tx db.TenantTx, checked SsoDomain) (SsoDomain, error) {
	// Again, under the lock: another organization may have verified a parent or a subdomain while DNS was asked.
	if err := lockDomainTree(ctx, tx, checked.Domain); err != nil {
		return SsoDomain{}, err
	}
	if err := refuseTaken(ctx, tx, checked.Domain); err != nil {
		return SsoDomain{}, err
	}
	verified, found, err := markVerified(ctx, tx, checked.Domain, checked.VerificationToken)
	if err != nil || found {
		return verified, err
	}
	current, err := findDomain(ctx, tx, checked.Domain)
	if err == nil && current.VerifiedAt == nil {
		err = apierr.New(apierr.SSODomainNotVerified, "")
	}
	return current, err
}

// checkRecord is nil when the TXT records of the domain hold its value; else SSO_DOMAIN_NOT_VERIFIED.
func (s *Service) checkRecord(ctx context.Context, row SsoDomain) error {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	records, err := s.resolver.LookupTXT(ctx, txtName(row.Domain))
	if err != nil {
		s.logger.Info("sso domain lookup failed", "tenant", row.TenantID, "error", err.Error())
	}
	if !slices.Contains(records, txtValue(row.VerificationToken)) {
		return apierr.New(apierr.SSODomainNotVerified, "")
	}
	return nil
}

// DeleteDomain removes a domain of the organization.
func (s *Service) DeleteDomain(ctx context.Context, tenantID, raw string) error {
	domain, err := storedDomain(raw)
	if err != nil {
		return err
	}
	return s.inTenant(ctx, tenantID, func(ctx context.Context, tx db.TenantTx) error {
		return removeDomain(ctx, tx, domain)
	})
}
