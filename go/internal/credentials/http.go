package credentials

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const (
	serviceKeysPath   = "/organization/service-keys"
	personalTokensTag = "Personal tokens"
	personalPath      = "/account/personal-tokens"
	serviceKeysTag    = "Service keys"
)

// Summary holds the fields every credential shows; never the hash or the secret.
type Summary struct {
	ID   string `json:"id" minLength:"1"`
	Name string `json:"name"`
	// Start is the first characters of the secret (prefix included), to recognise a key in a list.
	Start      *string `json:"start" nullable:"true"`
	CreatedAt  string  `json:"createdAt" format:"date-time"`
	ExpiresAt  *string `json:"expiresAt" nullable:"true" format:"date-time"`
	LastUsedAt *string `json:"lastUsedAt" nullable:"true" format:"date-time"`
	RevokedAt  *string `json:"revokedAt" nullable:"true" format:"date-time"`
}

// ServiceKey is a service key as listed.
type ServiceKey struct {
	Summary
	Role string `json:"role" enum:"viewer,member,admin"`
	// ProjectID is the only project the key may reach; null for the whole organization.
	ProjectID *string `json:"projectId" nullable:"true" minLength:"1"`
	// CreatedBy is the user who created it; null when unknown.
	CreatedBy *string `json:"createdBy" nullable:"true" minLength:"1"`
}

// CreatedServiceKey is a service key with its secret: returned by the create only.
type CreatedServiceKey struct {
	ServiceKey
	Secret string `json:"secret"`
}

// PersonalToken is a personal access token as listed.
type PersonalToken struct {
	Summary
	// OrganizationID is the organization the token is fixed to.
	OrganizationID string `json:"organizationId" minLength:"1"`
}

// CreatedPersonalToken is a personal token with its secret: returned by the create only.
type CreatedPersonalToken struct {
	PersonalToken
	Secret string `json:"secret"`
}

func summaryOf(c Credential) Summary {
	name := ""
	if c.Name != nil {
		name = *c.Name
	}
	s := Summary{
		ID: c.ID, Name: name, Start: c.Start,
		CreatedAt: wire.ISO(c.CreatedAt), ExpiresAt: wire.ISOPtr(c.ExpiresAt), LastUsedAt: wire.ISOPtr(c.LastRequest),
	}
	if !c.Enabled {
		// A revoked key is disabled and never touched again, so its last update is the revocation.
		revoked := wire.ISO(c.UpdatedAt)
		s.RevokedAt = &revoked
	}
	return s
}

func serviceKeyOf(c Credential) (ServiceKey, error) {
	m, err := ParseServiceMetadata(c.Metadata)
	if err != nil {
		return ServiceKey{}, err
	}
	out := ServiceKey{Summary: summaryOf(c), Role: m.Role}
	if m.ProjectID != "" {
		out.ProjectID = &m.ProjectID
	}
	if m.CreatedBy != "" {
		out.CreatedBy = &m.CreatedBy
	}
	return out, nil
}

func personalTokenOf(c Credential) (PersonalToken, error) {
	m, err := ParsePersonalMetadata(c.Metadata)
	if err != nil {
		return PersonalToken{}, err
	}
	return PersonalToken{Summary: summaryOf(c), OrganizationID: m.OrganizationID}, nil
}

type (
	listServiceKeysOutput struct{ Body []ServiceKey }
	listPersonalOutput    struct{ Body []PersonalToken }
	serviceKeyOutput      struct{ Body ServiceKey }
	createServiceOutput   struct{ Body CreatedServiceKey }
	personalTokenOutput   struct{ Body PersonalToken }
	createPersonalOutput  struct{ Body CreatedPersonalToken }
	keyInput              struct {
		KeyID string `path:"keyId" minLength:"1"`
	}
)

type createServiceKeyInput struct {
	Body struct {
		Name      string  `json:"name" minLength:"1" maxLength:"80"`
		Role      string  `json:"role" enum:"viewer,member,admin"`
		ProjectID *string `json:"projectId,omitempty" minLength:"1"`
		// ExpiresInDays omitted means the instance maximum (90 days unless CTXFLOW_SERVICE_KEY_MAX_DAYS sets another).
		ExpiresInDays *int `json:"expiresInDays,omitempty" minimum:"1" maximum:"36500"`
	}
}

type createPersonalTokenInput struct {
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"80"`
		// ExpiresInDays is required, at most one year.
		ExpiresInDays int `json:"expiresInDays" minimum:"1" maximum:"365"`
	}
}

// Register declares the operations of the credentials module on a.
func Register(a *api.API, svc *Service) {
	registerServiceKeys(a, svc)
	registerPersonalTokens(a, svc)
	registerIdentity(a, svc)
}

func creatorOf(t guard.Tenant) Creator {
	c := Creator{TenantID: t.TenantID, Role: t.Role, EmailVerified: t.EmailVerified}
	if t.Actor.Kind == guard.ActorUser {
		c.UserID = t.Actor.ID
	}
	return c
}

func registerServiceKeys(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "listServiceKeys", Method: http.MethodGet, Path: serviceKeysPath, Tags: []string{serviceKeysTag},
		Summary:     "Service keys of the organization, newest first",
		Description: "Revoked keys are included; expired keys are removed from time to time. Never includes the secret or its hash.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, guard.Can("apiKey", "read"),
		func(ctx context.Context, t guard.Tenant, _ *struct{}) (*listServiceKeysOutput, error) {
			rows, err := svc.ListServiceKeys(ctx, t.TenantID)
			if err != nil {
				return nil, err
			}
			out, err := slicesx.MapErr(rows, serviceKeyOf)
			return &listServiceKeysOutput{Body: out}, err
		})

	api.Register(a, api.Operation{
		ID: "createServiceKey", Method: http.MethodPost, Path: serviceKeysPath, Tags: []string{serviceKeysTag},
		Summary: "Creates a service key",
		Description: "A key owned by the organization, with a role (`viewer`, `member` or `admin`, never above the creator's) and, " +
			"optionally, one project it is limited to. The full secret is in this response only.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("apiKey", "create"),
		func(ctx context.Context, t guard.Tenant, in *createServiceKeyInput) (*createServiceOutput, error) {
			name, err := names.Trim(in.Body.Name, NameMaxLength)
			if err != nil {
				return nil, err
			}
			req := NewServiceKey{Name: name, Role: in.Body.Role, ExpiresInDays: in.Body.ExpiresInDays}
			if in.Body.ProjectID != nil {
				req.ProjectID = *in.Body.ProjectID
			}
			created, err := svc.CreateServiceKey(ctx, creatorOf(t), req)
			if err != nil {
				return nil, err
			}
			key, err := serviceKeyOf(created.Credential)
			return &createServiceOutput{Body: CreatedServiceKey{ServiceKey: key, Secret: created.Secret}}, err
		})

	api.Register(a, api.Operation{
		ID: "revokeServiceKey", Method: http.MethodPost, Path: serviceKeysPath + "/{keyId}/revoke", Tags: []string{serviceKeysTag},
		Summary:     "Revokes a service key",
		Description: "The key stops working at once, even when its creator has left the organization.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("apiKey", "revoke"),
		func(ctx context.Context, t guard.Tenant, in *keyInput) (*serviceKeyOutput, error) {
			row, err := svc.RevokeServiceKey(ctx, tenant.From(t), in.KeyID)
			if err != nil {
				return nil, err
			}
			key, err := serviceKeyOf(row)
			return &serviceKeyOutput{Body: key}, err
		})
}

func registerPersonalTokens(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "listPersonalTokens", Method: http.MethodGet, Path: personalPath, Tags: []string{personalTokensTag},
		Summary:     "Personal access tokens of the caller, newest first",
		Description: "Every token of the user, in any organization. Never includes the secret or its hash.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, guard.Session(),
		func(ctx context.Context, u guard.SessionUser, _ *struct{}) (*listPersonalOutput, error) {
			rows, err := svc.ListPersonalTokens(ctx, u.UserID)
			if err != nil {
				return nil, err
			}
			out, err := slicesx.MapErr(rows, personalTokenOf)
			return &listPersonalOutput{Body: out}, err
		})

	api.Register(a, api.Operation{
		ID: "createPersonalToken", Method: http.MethodPost, Path: personalPath, Tags: []string{personalTokensTag},
		Summary: "Creates a personal access token",
		Description: "Fixed to the active organization of the session and acting with the caller's role there. " +
			"It expires in 1 to 365 days. The full secret is in this response only. " +
			"With a mail transport configured, the caller must have confirmed the email.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.Can("project", "read"), // membership is the only requirement: the token acts with the caller's own role
		func(ctx context.Context, t guard.Tenant, in *createPersonalTokenInput) (*createPersonalOutput, error) {
			name, err := names.Trim(in.Body.Name, NameMaxLength)
			if err != nil {
				return nil, err
			}
			created, err := svc.CreatePersonalToken(ctx, creatorOf(t), NewPersonalToken{Name: name, ExpiresInDays: &in.Body.ExpiresInDays})
			if err != nil {
				return nil, err
			}
			token, err := personalTokenOf(created.Credential)
			return &createPersonalOutput{Body: CreatedPersonalToken{PersonalToken: token, Secret: created.Secret}}, err
		})

	api.Register(a, api.Operation{
		ID: "revokePersonalToken", Method: http.MethodPost, Path: personalPath + "/{keyId}/revoke", Tags: []string{personalTokensTag},
		Summary:     "Revokes a personal access token of the caller",
		Description: "Only the owner of the token can revoke it.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Session(),
		func(ctx context.Context, u guard.SessionUser, in *keyInput) (*personalTokenOutput, error) {
			row, err := svc.RevokePersonalToken(ctx, u.UserID, in.KeyID)
			if err != nil {
				return nil, err
			}
			token, err := personalTokenOf(row)
			return &personalTokenOutput{Body: token}, err
		})
}
