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
	Type string `json:"type" enum:"service_key,personal_token,oauth,session"`
	// ID is the id of the key, or the client id of an OAuth token; null for a session.
	ID *string `json:"id" nullable:"true"`
	// Name is the name of the key or of the OAuth client; null for a session.
	Name *string `json:"name" nullable:"true"`
	// ExpiresAt is when a key expires; null for an OAuth token or a session.
	ExpiresAt *string `json:"expiresAt" nullable:"true" format:"date-time"`
}

// CurrentUser is the user a credential stands for.
type CurrentUser struct {
	ID    string `json:"id" minLength:"1"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// CurrentOrganization is the organization a credential is valid in.
type CurrentOrganization struct {
	ID   string `json:"id" minLength:"1"`
	Name string `json:"name"`
}

// CurrentProject is the only project a key is limited to.
type CurrentProject struct {
	ID   string `json:"id" minLength:"1"`
	Name string `json:"name"`
}

// Current is who a credential is and where it is valid.
type Current struct {
	Credential CurrentCredential `json:"credential"`
	// User is null for a service key.
	User         api.Nullable[CurrentUser] `json:"user"`
	Organization CurrentOrganization       `json:"organization"`
	Role         string                    `json:"role" enum:"owner,admin,member,viewer"`
	// Project is null unless the key is limited to one project.
	Project api.Nullable[CurrentProject] `json:"project"`
}

type currentOutput struct{ Body Current }

func registerIdentity(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getCurrentCredential", Method: http.MethodGet, Path: "/whoami", Tags: []string{"Credentials"},
		Summary: "Who the credential of the request is",
		Description: "The credential, the user it stands for, its organization and role, and the project it is limited to. " +
			"Never includes the secret or its hash.",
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
	out := Authenticated{CredentialID: c.CredentialID, TenantID: t.TenantID, ProjectID: t.ProjectID}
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
