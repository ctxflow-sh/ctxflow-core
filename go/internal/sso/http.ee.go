// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package sso

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ConnectionBody is the OpenID Connect connection of an organization. It never holds the client secret.
type ConnectionBody struct {
	Issuer            string `json:"issuer"`
	ClientID          string `json:"clientId"`
	ClientSecretLast4 string `json:"clientSecretLast4" doc:"Last four characters of the client secret; empty for a short one."`
	DefaultRole       string `json:"defaultRole" enum:"member,viewer"`
	Enabled           bool   `json:"enabled"`
	CreatedAt         string `json:"createdAt" format:"date-time"`
	UpdatedAt         string `json:"updatedAt" format:"date-time"`
}

// DomainBody is an email domain of an organization and the DNS record that proves it.
type DomainBody struct {
	Domain     string  `json:"domain"`
	Status     string  `json:"status" enum:"pending,verified"`
	TXTName    string  `json:"txtName"`
	TXTValue   string  `json:"txtValue"`
	VerifiedAt *string `json:"verifiedAt" format:"date-time" nullable:"true"`
	CreatedAt  string  `json:"createdAt" format:"date-time"`
}

// SettingsBody is the single sign-on configuration of an organization.
type SettingsBody struct {
	RedirectURI string                       `json:"redirectUri" doc:"Callback URL to register in the identity provider."`
	Connection  api.Nullable[ConnectionBody] `json:"connection"`
	Domains     []DomainBody                 `json:"domains" nullable:"false"`
}

// ConnectionInputBody is the body of the save route.
type ConnectionInputBody struct {
	Issuer       string  `json:"issuer" maxLength:"2048"`
	ClientID     string  `json:"clientId" maxLength:"512"`
	ClientSecret *string `json:"clientSecret,omitempty" maxLength:"2048" writeOnly:"true" doc:"Required to create the connection and to change its issuer or client ID; without it the stored one stays."`
	DefaultRole  string  `json:"defaultRole" enum:"member,viewer"`
	Enabled      bool    `json:"enabled"`
}

type (
	connectionInput struct{ Body ConnectionInputBody }
	domainInput     struct {
		Body struct {
			Domain string `json:"domain" maxLength:"253"`
		}
	}
	domainPath struct {
		Domain string `path:"domain" minLength:"1"`
	}
	settingsOutput   struct{ Body SettingsBody }
	connectionOutput struct{ Body ConnectionBody }
	domainOutput     struct{ Body DomainBody }
	emptyOutput      struct{}
)

const (
	connectionPath = "/sso/connection"
	domainsPath    = "/sso/domains"
	domainPathT    = domainsPath + "/{domain}"
	resource       = "sso"
)

func operation(id, method, path, summary string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Single sign-on"}, Summary: summary,
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: errs,
	}
}

// removal is an operation that removes something and answers with no content.
func removal(id, path, summary string) api.Operation {
	op := operation(id, http.MethodDelete, path, summary, apierr.NotFound).AsDestructive()
	op.SuccessStatus = http.StatusNoContent
	return op
}

// paid declares an operation of single sign-on for a role that may do action.
func paid[I, O any](a *api.API, gate license.Gate, op api.Operation, action string,
	h func(ctx context.Context, t guard.Tenant, in *I) (*O, error),
) {
	license.FeatureOperation(a, gate, license.FeatureSSO, op, guard.Can(resource, action), h)
}

// Register declares the operations of the single sign-on configuration on a, behind the license gate.
func Register(a *api.API, gate license.Gate, s *Service) {
	registerConnection(a, gate, s)
	registerDomains(a, gate, s)
}

func connectionBody(c SsoConnection) ConnectionBody {
	return ConnectionBody{
		Issuer: c.Issuer, ClientID: c.ClientID, ClientSecretLast4: c.ClientSecretLast4, DefaultRole: c.DefaultRole,
		Enabled: c.Enabled, CreatedAt: wire.ISO(c.CreatedAt), UpdatedAt: wire.ISO(c.UpdatedAt),
	}
}

func domainBody(d SsoDomain) DomainBody {
	status := "pending"
	if d.VerifiedAt != nil {
		status = "verified"
	}
	return DomainBody{
		Domain: d.Domain, Status: status, TXTName: txtName(d.Domain), TXTValue: txtValue(d.VerificationToken),
		VerifiedAt: wire.ISOPtr(d.VerifiedAt), CreatedAt: wire.ISO(d.CreatedAt),
	}
}

func registerConnection(a *api.API, gate license.Gate, s *Service) {
	paid(a, gate, operation("getSsoSettings", http.MethodGet, "/sso", "Single sign-on settings of the organization"), "read",
		func(ctx context.Context, t guard.Tenant, _ *struct{}) (*settingsOutput, error) {
			settings, err := s.Settings(ctx, t.TenantID)
			if err != nil {
				return nil, err
			}
			out := &settingsOutput{Body: SettingsBody{RedirectURI: s.RedirectURI(), Domains: slicesx.Map(settings.Domains, domainBody)}}
			if settings.Connection != nil {
				out.Body.Connection = api.Some(connectionBody(*settings.Connection))
			}
			return out, nil
		})
	paid(a, gate, operation("putSsoConnection", http.MethodPut, connectionPath, "Save the single sign-on connection",
		apierr.SSODiscoveryFailed), "configure",
		func(ctx context.Context, t guard.Tenant, in *connectionInput) (*connectionOutput, error) {
			row, err := s.PutConnection(ctx, t.TenantID, ConnectionInput{
				Issuer: in.Body.Issuer, ClientID: in.Body.ClientID, ClientSecret: in.Body.ClientSecret,
				DefaultRole: in.Body.DefaultRole, Enabled: in.Body.Enabled,
			})
			if err != nil {
				return nil, err
			}
			return &connectionOutput{Body: connectionBody(row)}, nil
		})
	paid(a, gate, removal("deleteSsoConnection", connectionPath, "Delete the single sign-on connection"), "configure",
		func(ctx context.Context, t guard.Tenant, _ *struct{}) (*emptyOutput, error) {
			if err := s.DeleteConnection(ctx, t.TenantID); err != nil {
				return nil, err
			}
			return &emptyOutput{}, nil
		})
}

func registerDomains(a *api.API, gate license.Gate, s *Service) {
	add := operation("addSsoDomain", http.MethodPost, domainsPath, "Add an email domain",
		apierr.SSODomainNotAllowed, apierr.SSODomainTaken, apierr.Conflict)
	add.SuccessStatus = http.StatusCreated
	paid(a, gate, add, "configure", func(ctx context.Context, t guard.Tenant, in *domainInput) (*domainOutput, error) {
		row, err := s.AddDomain(ctx, t.TenantID, in.Body.Domain)
		if err != nil {
			return nil, err
		}
		return &domainOutput{Body: domainBody(row)}, nil
	})
	paid(a, gate, operation("verifySsoDomain", http.MethodPost, domainPathT+"/verify", "Verify an email domain",
		apierr.NotFound, apierr.SSODomainNotVerified, apierr.SSODomainTaken), "configure",
		func(ctx context.Context, t guard.Tenant, in *domainPath) (*domainOutput, error) {
			row, err := s.VerifyDomain(ctx, t.TenantID, in.Domain)
			if err != nil {
				return nil, err
			}
			return &domainOutput{Body: domainBody(row)}, nil
		})
	paid(a, gate, removal("deleteSsoDomain", domainPathT, "Delete an email domain"), "configure",
		func(ctx context.Context, t guard.Tenant, in *domainPath) (*emptyOutput, error) {
			if err := s.DeleteDomain(ctx, t.TenantID, in.Domain); err != nil {
				return nil, err
			}
			return &emptyOutput{}, nil
		})
}
