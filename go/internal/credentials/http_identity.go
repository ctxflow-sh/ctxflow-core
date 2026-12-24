package credentials

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// CurrentCredential describes the credential of a request; never its secret or hash.
type CurrentCredential struct {
	Type      string  `json:"type" enum:"service_key,personal_token,oauth,session" doc:"What proved the request: a service key, a personal token, an OAuth access token or the session of the browser."`
	ID        *string `json:"id" nullable:"true" doc:"The id of the service key or personal token; for oauth, the client id. Null for a session."`
	Name      *string `json:"name" nullable:"true" doc:"The name of the key, or of the OAuth client. Null for a session, and for a key with no name."`
	ExpiresAt *string `json:"expiresAt" nullable:"true" format:"date-time" doc:"When the key expires; for oauth, when the access token of this request expires. Null for a session and for a key that never expires."`
}

// CurrentUser is the user a credential stands for.
type CurrentUser struct {
	ID    string `json:"id" minLength:"1" doc:"The id of the user."`
	Name  string `json:"name" doc:"The name of the user."`
	Email string `json:"email" doc:"The email of the user."`
}

// CurrentOrganization is the organization a credential is valid in.
type CurrentOrganization struct {
	ID   string `json:"id" minLength:"1" doc:"The id of the organization."`
	Name string `json:"name" doc:"The name of the organization."`
}

// CurrentProject is the only project a key is limited to.
type CurrentProject struct {
	ID   string `json:"id" minLength:"1" doc:"The id of the project."`
	Name string `json:"name" doc:"The name of the project."`
}

// Current is who a credential is and where it is valid.
type Current struct {
	Credential   CurrentCredential            `json:"credential" doc:"The credential of the request."`
	User         api.Nullable[CurrentUser]    `json:"user" doc:"The user the credential stands for. Null for a service key."`
	Organization CurrentOrganization          `json:"organization" doc:"The organization where the credential is valid."`
	Role         string                       `json:"role" enum:"owner,admin,member,viewer" doc:"The role of the credential in the organization."`
	Project      api.Nullable[CurrentProject] `json:"project" doc:"The only project the credential may use. Null unless the key is limited to one project."`
}

type currentOutput struct{ Body Current }

func registerIdentity(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getCurrentCredential", Method: http.MethodGet, Path: "/whoami", Tags: []string{"Credentials"},
		Summary: "Who the credential of the request is",
		Description: "The credential, the user it stands for, its organization and role, and the project it is limited to. " +
			"Never includes the secret or its hash. An ingest key is not accepted here: use GET /v1/whoami.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP: &api.MCP{Expose: false},
	}, guard.PermissionCaller(guard.Permissions{"project": {"read"}}), // every role holds it
		func(ctx context.Context, c guard.Caller, _ *struct{}) (*currentOutput, error) {
			who := authenticatedOf(c)
			identity, err := svc.Identify(ctx, who)
			if err != nil {
				return nil, err
			}
			return &currentOutput{Body: currentOf(who, c.Tenant.Role, identity)}, nil
		})
}

// authenticatedOf is what the guard established about the caller.
func authenticatedOf(c guard.Caller) Authenticated {
	t := c.Tenant
	out := Authenticated{CredentialID: c.CredentialID, TenantID: t.TenantID, ProjectID: t.ProjectID, ExpiresAt: c.ExpiresAt}
	if t.Actor.Kind == guard.ActorUser {
		out.UserID = t.Actor.ID
	}
	switch c.Credential {
	case guard.CredentialSession:
		out.Type = IdentitySession
	case guard.CredentialOAuth:
		out.Type = IdentityOAuth
	case guard.CredentialKey:
		out.Type = IdentityPersonalToken
		if t.Actor.Kind == guard.ActorService {
			out.Type = IdentityServiceKey
		}
	}
	return out
}

func currentOf(who Authenticated, role string, identity Identity) Current {
	out := Current{
		Credential:   CurrentCredential{Type: string(who.Type), Name: identity.Name, ExpiresAt: wire.ISOPtr(identity.ExpiresAt)},
		Organization: CurrentOrganization(identity.Organization),
		Role:         role,
		User:         api.NullableOf((*CurrentUser)(identity.User)),
		Project:      api.NullableOf((*CurrentProject)(identity.Project)),
	}
	if who.CredentialID != "" {
		out.Credential.ID = &who.CredentialID
	}
	return out
}
