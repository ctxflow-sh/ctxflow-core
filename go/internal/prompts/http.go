package prompts

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// VariantBody is one version a publication serves and its weight out of 100.
type VariantBody struct {
	Version int `json:"version" minimum:"1" maximum:"2147483647"`
	Weight  int `json:"weight" minimum:"1" maximum:"100"`
}

func toVariantBody(v Variant) VariantBody {
	return VariantBody{Version: int(v.Version), Weight: int(v.Weight)}
}

// LiveBody is what one environment serves.
type LiveBody struct {
	EnvironmentID string        `json:"environmentId"`
	PublishedAt   string        `json:"publishedAt" format:"date-time"`
	Variants      []VariantBody `json:"variants" nullable:"false"`
}

func toLiveBody(l Live) LiveBody {
	return LiveBody{EnvironmentID: l.EnvironmentID, PublishedAt: wire.ISO(l.PublishedAt), Variants: slicesx.Map(l.Variants, toVariantBody)}
}

// PromptBody is a prompt of a project.
type PromptBody struct {
	ID string `json:"id"`
	// Name is unique in the project, archived prompts included.
	Name        string `json:"name"`
	Description string `json:"description"`
	// ArchivedAt is when the prompt was archived; null for an active prompt.
	ArchivedAt    *string `json:"archivedAt" format:"date-time" nullable:"true"`
	CreatedAt     string  `json:"createdAt" format:"date-time"`
	LatestVersion int     `json:"latestVersion"`
	// Live has one item for each environment the prompt is published in.
	Live []LiveBody `json:"live" nullable:"false"`
}

func toPromptBody(p Prompted) PromptBody {
	return PromptBody{
		ID: p.ID, Name: p.Name, Description: p.Description, ArchivedAt: wire.ISOPtr(p.ArchivedAt),
		CreatedAt: wire.ISO(p.CreatedAt), LatestVersion: int(p.LatestVersion), Live: slicesx.Map(p.Live, toLiveBody),
	}
}

// VersionBody is one text of a prompt. It never changes.
type VersionBody struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Text    string `json:"text"`
	Note    string `json:"note"`
	// CreatedBy is the user id of the author, or "service:<key id>" for a service key.
	CreatedBy string `json:"createdBy"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// Variables are the distinct names of the `{{name}}` variables of the text, in order of first use.
	Variables []string `json:"variables" nullable:"false"`
}

func toVersionBody(v PromptVersion) VersionBody {
	return VersionBody{
		ID: v.ID, Version: int(v.Version), Text: v.Text, Note: v.Note, CreatedBy: v.CreatedBy, CreatedAt: wire.ISO(v.CreatedAt),
		Variables: variables(v.Text),
	}
}

// RolloutBody is one publication of a prompt in an environment.
type RolloutBody struct {
	ID string `json:"id"`
	// CreatedBy is the user id of who published, or "service:<key id>" for a service key.
	CreatedBy string `json:"createdBy"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// Variants are by ascending version.
	Variants []VariantBody `json:"variants" nullable:"false"`
}

func toRolloutBody(r Rollout) RolloutBody {
	return RolloutBody{ID: r.ID, CreatedBy: r.CreatedBy, CreatedAt: wire.ISO(r.CreatedAt), Variants: slicesx.Map(r.Variants, toVariantBody)}
}

// VersionPageBody is a page of the versions of a prompt.
type VersionPageBody struct {
	Items      []VersionBody `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}

func toVersionPageBody(p pagecursor.Page[PromptVersion]) VersionPageBody {
	return VersionPageBody{Items: slicesx.Map(p.Items, toVersionBody), NextCursor: p.Next}
}

// RolloutPageBody is a page of the publications of a prompt in an environment.
type RolloutPageBody struct {
	Items      []RolloutBody `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}

func toRolloutPageBody(p pagecursor.Page[Rollout]) RolloutPageBody {
	return RolloutPageBody{Items: slicesx.Map(p.Items, toRolloutBody), NextCursor: p.Next}
}

// NewPromptBody is the body of the create route.
type NewPromptBody struct {
	Name        string `json:"name" pattern:"^[a-z0-9][a-z0-9._-]{0,127}$" doc:"Name the application asks for, unique in the project (archived prompts included); it cannot be changed."`
	Text        string `json:"text" minLength:"1" maxLength:"100000" doc:"Text of version 1; {{name}} is a variable that the application fills."`
	Description string `json:"description,omitempty" maxLength:"500" doc:"What the prompt is for."`
	Note        string `json:"note,omitempty" maxLength:"500" doc:"A note about version 1."`
}

// PromptPatchBody is the body of the update route: at least one field.
type PromptPatchBody struct {
	Description *string `json:"description,omitempty" maxLength:"500" doc:"What the prompt is for."`
	Archived    *bool   `json:"archived,omitempty" doc:"true archives the prompt, false brings it back; what it has published stays."`
}

// NewVersionBody is the body of the route that adds a version.
type NewVersionBody struct {
	Text string `json:"text" minLength:"1" maxLength:"100000" doc:"Text of the version; {{name}} is a variable that the application fills."`
	Note string `json:"note,omitempty" maxLength:"500" doc:"What changed in this version."`
}

// PublishBody is the body of the publish route.
type PublishBody struct {
	Variants []VariantBody `json:"variants" minItems:"1" maxItems:"10" nullable:"false" doc:"The versions to serve, each with its weight: no version twice, and the weights sum 100."`
}

type (
	listInput struct {
		ProjectID       string `path:"projectId" minLength:"1"`
		IncludeArchived bool   `query:"includeArchived" doc:"Also list the archived prompts."`
	}
	createInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewPromptBody
	}
	promptPath struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PromptID  string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
	}
	updateInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PromptID  string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
		Body      PromptPatchBody
	}
	versionInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PromptID  string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
		Body      NewVersionBody
	}
	listVersionsInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		PromptID  string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
		Cursor    string `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page."`
		Limit     int    `query:"limit" default:"20" minimum:"1" maximum:"50" doc:"Versions per page."`
	}
	listRolloutsInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		PromptID      string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
		Cursor        string `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page."`
		Limit         int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Publications per page."`
	}
	publishInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		PromptID      string `path:"promptId" minLength:"1" doc:"The prompt: an id from listPrompts."`
		Body          PublishBody
	}
)

const (
	promptsPath    = "/projects/{projectId}/prompts"
	promptItemPath = promptsPath + "/{promptId}"
	versionsPath   = promptItemPath + "/versions"
	publishedPath  = "/projects/{projectId}/environments/{environmentId}/prompts/{promptId}/rollouts"
	resource       = "prompt"
	// maxTextBody holds the longest text a version takes, however the JSON escapes it.
	maxTextBody = 2 << 20
)

func operation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Prompts"}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// What the MCP server says about where the ids of a tool come from.
const (
	takesProject = "Takes a project id from listProjects."
	takesPrompt  = "Takes a project id from listProjects and a prompt id from listPrompts."
	takesRollout = "Takes a project id from listProjects, a prompt id from listPrompts and an environment id from listEnvironments."
)

// readable is an operation that the MCP server offers too, described to a model by description.
func readable(op api.Operation, description string) api.Operation {
	op.MCP = &api.MCP{Expose: true, Description: description}
	return op
}

// takesText is an operation whose body holds the text of a version.
func takesText(op api.Operation) api.Operation {
	op.MaxBodyBytes = maxTextBody
	return op
}

// Register declares the operations of the prompts on a.
func Register(a *api.API, s *Service) {
	registerPrompts(a, s)
	registerChanges(a, s)
	registerVersions(a, s)
	registerRollouts(a, s)
}

func registerPrompts(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *listInput) ([]Prompted, error) {
		return s.List(ctx, c, in.ProjectID, in.IncludeArchived)
	}
	api.Register(a, readable(operation("listPrompts", http.MethodGet, promptsPath, "Prompts of a project",
		"By name, each with what every environment serves. Archived prompts only with `includeArchived`.", apierr.NotFound), takesProject),
		guard.Can(resource, "read"), api.RespondList(list, toPromptBody))
	get := func(ctx context.Context, c tenant.Context, in *promptPath) (Prompted, error) {
		return s.Get(ctx, c, in.ProjectID, in.PromptID)
	}
	api.Register(a, readable(operation("getPrompt", http.MethodGet, promptItemPath, "A prompt",
		"With its newest version number and what every environment serves.", apierr.NotFound), takesPrompt),
		guard.Can(resource, "read"), api.Respond(get, toPromptBody))
}

func registerChanges(a *api.API, s *Service) {
	add := func(ctx context.Context, c tenant.Context, in *createInput) (Prompted, error) {
		return s.Create(ctx, c, in.ProjectID, NewPrompt{
			Name: in.Body.Name, Description: in.Body.Description, Text: in.Body.Text, Note: in.Body.Note,
		})
	}
	api.Register(a, takesText(operation("createPrompt", http.MethodPost, promptsPath, "Add a prompt",
		"Stores the text as version 1 and publishes nothing. 409 `CONFLICT` when the name is in use, by an archived prompt "+
			"too. Member, admin and owner.", apierr.NotFound, apierr.Conflict)),
		guard.Can(resource, "create"), api.Respond(add, toPromptBody))
	change := func(ctx context.Context, c tenant.Context, in *updateInput) (Prompted, error) {
		return s.Update(ctx, c, in.ProjectID, in.PromptID, Patch(in.Body))
	}
	api.Register(a, operation("updatePrompt", http.MethodPatch, promptItemPath, "Change a prompt",
		"Its description, and whether it is archived. An archived prompt is not listed by default and takes no new version "+
			"nor publication; what it has published stays. Member, admin and owner.", apierr.NotFound),
		guard.Can(resource, "create"), api.Respond(change, toPromptBody))
}

func registerVersions(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *listVersionsInput) (pagecursor.Page[PromptVersion], error) {
		ref := PromptRef{ProjectID: in.ProjectID, PromptID: in.PromptID}
		return s.Versions(ctx, c, ref, pagecursor.Request{Cursor: in.Cursor, Limit: in.Limit})
	}
	api.Register(a, readable(operation("listPromptVersions", http.MethodGet, versionsPath, "Versions of a prompt",
		"Newest first, paged with a cursor.", apierr.NotFound), takesPrompt), guard.Can(resource, "read"), api.Respond(list, toVersionPageBody))
	add := func(ctx context.Context, c tenant.Context, in *versionInput) (PromptVersion, error) {
		return s.CreateVersion(ctx, c, in.ProjectID, in.PromptID, NewVersion{Text: in.Body.Text, Note: in.Body.Note})
	}
	create := takesText(operation("createPromptVersion", http.MethodPost, versionsPath, "Add a version to a prompt",
		"It publishes nothing. 409 `CONFLICT` when the prompt is archived. Member, admin and owner.", apierr.NotFound, apierr.Conflict))
	api.Register(a, create, guard.Can(resource, "create"), api.Respond(add, toVersionBody))
}

func registerRollouts(a *api.API, s *Service) {
	publish := func(ctx context.Context, c tenant.Context, in *publishInput) (Rollout, error) {
		variants := slicesx.Map(in.Body.Variants, func(v VariantBody) Variant {
			return Variant{Version: wire.Int32(v.Version), Weight: wire.Int32(v.Weight)}
		})
		return s.Publish(ctx, c, Publication{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, PromptID: in.PromptID}, variants)
	}
	api.Register(a, operation("publishPrompt", http.MethodPost, publishedPath, "Publish a prompt in an environment",
		"One version with weight 100, or several that share the calls by their weights. 409 `CONFLICT` when the prompt is "+
			"archived. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "publish"), api.Respond(publish, toRolloutBody))
	list := func(ctx context.Context, c tenant.Context, in *listRolloutsInput) (pagecursor.Page[Rollout], error) {
		where := Publication{ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID, PromptID: in.PromptID}
		return s.Rollouts(ctx, c, where, pagecursor.Request{Cursor: in.Cursor, Limit: in.Limit})
	}
	api.Register(a, readable(operation("listPromptRollouts", http.MethodGet, publishedPath, "Publications of a prompt in an environment",
		"Newest first, paged with a cursor; the first one of the first page is live.", apierr.NotFound), takesRollout),
		guard.Can(resource, "read"), api.Respond(list, toRolloutPageBody))
}
