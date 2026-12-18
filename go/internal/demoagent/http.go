package demoagent

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projects"
)

const tag = "Demo agent"

// CreatedBody is the demo project and the environment that holds its sample data.
type CreatedBody struct {
	Project projects.ProjectBody `json:"project"`
	// EnvironmentID is the Development environment that holds the sample data.
	EnvironmentID string `json:"environmentId" minLength:"1"`
	SampleSpans   int    `json:"sampleSpans" minimum:"0"`
}

// SessionBody is an embed session: the iframe URL with its short token.
type SessionBody struct {
	ProjectID     string `json:"projectId" minLength:"1"`
	EnvironmentID string `json:"environmentId" minLength:"1"`
	EmbedURL      string `json:"embedUrl" format:"uri"`
	// Token is the short token of EmbedURL, for the refresh messages.
	Token string `json:"token" minLength:"1"`
	// Origin is the origin of the service: the one to check on `postMessage`.
	Origin    string `json:"origin" format:"uri"`
	ExpiresAt string `json:"expiresAt" format:"date-time"`
}

type (
	createdOutput struct{ Body CreatedBody }
	sessionOutput struct{ Body SessionBody }
)

// Register declares the operations of the demo agent on a.
func Register(a *api.API, s *Service) {
	api.Register(a, api.Operation{
		ID: "createDemoAgentProject", Method: http.MethodPost, Path: "/demo-agent/project", Tags: []string{tag},
		Summary: "Create the demo agent project with sample data",
		Description: "Creates the demo project (the first free name of `demo-agent`, `demo-agent-2`, …) with its default environments and loads sample " +
			"spans into Development. 404 `NOT_FOUND` when the demo agent is not configured; 409 `CONFLICT` when the organization already has a demo " +
			"project; 409 `LIMIT_EXCEEDED` at `projects.max`.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound, apierr.Conflict, apierr.LimitExceeded},
	}, guard.Permission(guard.Permissions{"project": {"create"}}), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*createdOutput, error) {
		created, err := s.Create(ctx, tenant.From(t))
		if err != nil {
			return nil, err
		}
		return &createdOutput{Body: CreatedBody{
			Project: projects.ToBody(created.Project), EnvironmentID: created.EnvironmentID, SampleSpans: created.SampleSpans,
		}}, nil
	})
	api.Register(a, api.Operation{
		ID: "openDemoAgentSession", Method: http.MethodPost, Path: "/demo-agent/session", Tags: []string{tag},
		Summary: "Open an embed session of the demo agent",
		Description: "Returns the URL of the iframe, with a short token. 404 `NOT_FOUND` when the demo agent is off, cannot chat or the project does " +
			"not exist; 503 `UNAVAILABLE` when the service cannot be reached.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
		Errors: []apierr.Code{apierr.NotFound, apierr.Unavailable},
	}, guard.Permission(guard.Permissions{"apiKey": {"create"}}), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*sessionOutput, error) {
		session, err := s.OpenSession(ctx, tenant.From(t))
		if err != nil {
			return nil, err
		}
		return &sessionOutput{Body: SessionBody{
			ProjectID: session.ProjectID, EnvironmentID: session.EnvironmentID, EmbedURL: session.EmbedURL, Token: session.Token,
			Origin: session.Origin, ExpiresAt: wire.ISO(session.ExpiresAt),
		}}, nil
	})
}
