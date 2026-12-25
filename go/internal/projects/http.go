package projects

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
)

// ProjectBody is a project of the organization, as every project endpoint returns it.
type ProjectBody struct {
	ID       string `json:"id"`
	TenantID string `json:"tenantId"`
	Name     string `json:"name"`
	// Slug is the stable identifier of the project in URLs and exports: it does not change when the project is renamed.
	Slug      string `json:"slug"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// Kind is "demo" for the sample project of the demo agent, "standard" otherwise.
	Kind string `json:"kind" enum:"demo,standard"`
	// StoreText is "Store text": content attributes are kept in span_text.
	StoreText bool `json:"storeText"`
	// TextRetentionDays is the days the text is kept, from its arrival.
	TextRetentionDays int `json:"textRetentionDays"`
	// DeletedAt is always null here: a deleted project is hidden from every read.
	DeletedAt *string `json:"deletedAt" format:"date-time" nullable:"true"`
}

// ToBody maps a project to its wire form.
func ToBody(p Project) ProjectBody {
	return ProjectBody{
		ID: p.ID, TenantID: p.TenantID, Name: p.Name, Slug: p.Slug, CreatedAt: wire.ISO(p.CreatedAt), Kind: p.Kind,
		StoreText: p.StoreText, TextRetentionDays: int(p.TextRetentionDays), DeletedAt: wire.ISOPtr(p.DeletedAt),
	}
}

// SettingsBody is the text settings of a project.
type SettingsBody struct {
	StoreText         bool `json:"storeText"`
	TextRetentionDays int  `json:"textRetentionDays"`
}

// NameBody is the body of the create and rename routes.
type NameBody struct {
	Name string `json:"name" doc:"Name of the project, 1 to 80 characters after trimming."`
}

// SettingsPatchBody is the body of the settings route: at least one field.
type SettingsPatchBody struct {
	StoreText         *bool `json:"storeText,omitempty" doc:"Whether new text of prompts, answers and other content is stored; turning it off does not delete the text already stored."`
	TextRetentionDays *int  `json:"textRetentionDays,omitempty" minimum:"1" maximum:"3650" doc:"Days the text is kept, from its arrival."`
}

type projectPath struct {
	ProjectID string `path:"projectId" minLength:"1"`
}

type (
	listOutput     struct{ Body []ProjectBody }
	projectOutput  struct{ Body ProjectBody }
	settingsOutput struct{ Body SettingsBody }
	createInput    struct{ Body NameBody }
	renameInput    struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NameBody
	}
	settingsInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      SettingsPatchBody
	}
	pendingOutput struct{ Body []purge.PendingDeletionBody }
)

// Register declares the operations of the projects module on a.
func Register(a *api.API, s *Service) {
	registerReads(a, s)
	registerWrites(a, s)
	registerLifecycle(a, s)
}

func registerReads(a *api.API, s *Service) {
	api.Register(a, api.Operation{
		ID: "listProjects", Method: http.MethodGet, Path: "/projects", Tags: []string{"Projects"},
		Summary: "Projects of the active organization", Description: "Newest first.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP: &api.MCP{Expose: true, Description: "Start here: returns the project ids that the other tools need. Call listEnvironments " +
			"with a project id to get the environment ids that every environment read needs."},
		Text: api.TextOutput{Fields: []string{"id", "name", "slug", "storeText", "textRetentionDays", "createdAt", "deletedAt"}},
	}, guard.Can("project", "read"), func(ctx context.Context, t guard.Tenant, _ *struct{}) (*listOutput, error) {
		rows, err := s.List(ctx, tenant.From(t))
		if err != nil {
			return nil, err
		}
		out := make([]ProjectBody, len(rows))
		for i, p := range rows {
			out[i] = ToBody(p)
		}
		return &listOutput{Body: out}, nil
	})
	api.Register(a, api.Operation{
		ID: "getProject", Method: http.MethodGet, Path: "/projects/{projectId}", Tags: []string{"Projects"}, Summary: "One project",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("project", "read"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*projectOutput, error) {
		p, err := s.Get(ctx, tenant.From(t), in.ProjectID)
		if err != nil {
			return nil, err
		}
		return &projectOutput{Body: ToBody(p)}, nil
	})
}

func registerWrites(a *api.API, s *Service) {
	api.Register(a, api.Operation{
		ID: "createProject", Method: http.MethodPost, Path: "/projects", Tags: []string{"Projects"},
		Summary: "Create a project with its default environments",
		Description: "Creates the Development, Staging and Production environments with it. 409 `LIMIT_EXCEEDED` at `projects.max`; " +
			"409 `CONFLICT` when the name is in use; 403 `FORBIDDEN` when the organization is pending deletion.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeOrganization, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.Conflict, apierr.LimitExceeded},
	}, guard.Can("project", "create"), func(ctx context.Context, t guard.Tenant, in *createInput) (*projectOutput, error) {
		p, err := s.Create(ctx, tenant.From(t), in.Body.Name, KindStandard)
		if err != nil {
			return nil, err
		}
		return &projectOutput{Body: ToBody(p)}, nil
	})
	api.Register(a, api.Operation{
		ID: "renameProject", Method: http.MethodPatch, Path: "/projects/{projectId}", Tags: []string{"Projects"},
		Summary: "Rename a project", Description: "The slug is its stable identifier and does not change.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("project", "update"), func(ctx context.Context, t guard.Tenant, in *renameInput) (*projectOutput, error) {
		p, err := s.Rename(ctx, tenant.From(t), in.ProjectID, in.Body.Name)
		if err != nil {
			return nil, err
		}
		return &projectOutput{Body: ToBody(p)}, nil
	})
	api.Register(a, api.Operation{
		ID: "updateProjectSettings", Method: http.MethodPatch, Path: "/projects/{projectId}/settings", Tags: []string{"Projects"},
		Summary:     "Change the text settings of a project",
		Description: "\"Store text\" and the retention in days. A retention above `retention.max_days` is refused with 409 `LIMIT_EXCEEDED`.",
		Audience:    api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound, apierr.LimitExceeded}, Destructive: true,
	}, guard.Can("project", "update"), func(ctx context.Context, t guard.Tenant, in *settingsInput) (*settingsOutput, error) {
		row, err := s.UpdateSettings(ctx, tenant.From(t), in.ProjectID,
			SettingsPatch{StoreText: in.Body.StoreText, TextRetentionDays: in.Body.TextRetentionDays})
		if err != nil {
			return nil, err
		}
		return &settingsOutput{Body: SettingsBody{StoreText: row.StoreText, TextRetentionDays: int(row.TextRetentionDays)}}, nil
	})
}

// internal is the declaration of an operation that is not part of the public API.
func internal(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: "/projects/{projectId}" + path, Tags: []string{"Projects"}, Summary: summary, Description: description,
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: errs,
	}
}

func registerLifecycle(a *api.API, s *Service) {
	api.Register(a, internal("deleteProject", http.MethodDelete, "", "Delete a project with its environments",
		"It disappears at once and its API keys stop working (401); its data is purged after the grace period.", apierr.NotFound),
		guard.Can("project", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*purge.DeleteOutput, error) {
			m, err := s.Delete(ctx, tenant.From(t), in.ProjectID)
			if err != nil {
				return nil, err
			}
			return &purge.DeleteOutput{Body: purge.ToDeleteResult(m)}, nil
		})
	api.Register(a, internal("getProjectPendingImpact", http.MethodGet, "/pending-impact",
		"What \"Delete now\" removes for a project pending deletion", "Counts only. Owner and admin.", apierr.NotFound),
		guard.Can("project", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*purge.ImpactOutput, error) {
			i, err := s.PendingImpact(ctx, tenant.From(t), in.ProjectID)
			if err != nil {
				return nil, err
			}
			return &purge.ImpactOutput{Body: purge.ToDeleteImpact(i)}, nil
		})
	api.Register(a, internal("getProjectDeleteImpact", http.MethodGet, "/delete-impact", "What deleting the project removes",
		"Environments, spans (approximate), active keys and the last ingest.", apierr.NotFound),
		guard.Can("project", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*purge.ImpactOutput, error) {
			i, err := s.DeleteImpact(ctx, tenant.From(t), in.ProjectID)
			if err != nil {
				return nil, err
			}
			return &purge.ImpactOutput{Body: purge.ToDeleteImpact(i)}, nil
		})
	api.Register(a, internal("listDeletedEnvironments", http.MethodGet, "/deleted-environments",
		"Environments of the project that can still be restored", "Owner and admin."),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*pendingOutput, error) {
			rows, err := s.DeletedEnvironments(ctx, tenant.From(t), in.ProjectID)
			if err != nil {
				return nil, err
			}
			return &pendingOutput{Body: purge.ToPendingDeletions(rows)}, nil
		})
	api.Register(a, internal("purgeProjectNow", http.MethodPost, "/purge", "\"Delete now\" for a project pending deletion",
		"Marks it, and the environments deleted with it, to be purged without waiting for the grace period, and starts the purge. "+
			"It cannot be undone. 404 when it is not marked deleted; 409 when its organization is deleted too. Owner and admin.",
		apierr.NotFound, apierr.Conflict),
		guard.Can("project", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*purge.NowOutput, error) {
			if err := s.PurgeNow(ctx, tenant.From(t), in.ProjectID); err != nil {
				return nil, err
			}
			return &purge.NowOutput{Body: purge.NowResultBody{Purging: true}}, nil
		})
	api.Register(a, internal("restoreProject", http.MethodPost, "/restore", "Undo the delete of a project inside its grace period",
		"The project, the environments deleted with it and the API keys that the delete revoked come back. 404 when it is not marked "+
			"deleted; 409 once its purge has started. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can("project", "delete"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*purge.RestoreOutput, error) {
			if err := s.Restore(ctx, tenant.From(t), in.ProjectID); err != nil {
				return nil, err
			}
			return &purge.RestoreOutput{Body: purge.RestoreResultBody{Restored: true}}, nil
		})
}
