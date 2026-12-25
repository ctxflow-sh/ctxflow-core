package evals

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// FieldBody is a score field of a project.
type FieldBody struct {
	ID string `json:"id"`
	// Name is unique in the project, archived fields included.
	Name string `json:"name"`
	// ValueType is "number" (0 to 1, 1 is best), "like" (like or dislike) or "text". It never changes.
	ValueType string `json:"valueType" enum:"number,like,text"`
	// AppliesTo is what the field scores: "answer" (one turn, or a part of it) or "conversation". It never changes.
	AppliesTo   string `json:"appliesTo" enum:"answer,conversation"`
	Description string `json:"description"`
	// Position is the order of the field in the list, lowest first.
	Position int `json:"position"`
	// Annotatable is true when people are offered the field.
	Annotatable bool   `json:"annotatable"`
	CreatedAt   string `json:"createdAt" format:"date-time"`
	// ArchivedAt is when the field was removed from the project; null for an active field.
	ArchivedAt *string `json:"archivedAt" format:"date-time" nullable:"true"`
}

func toFieldBody(f ScoreConfig) FieldBody {
	return FieldBody{
		ID: f.ID, Name: f.Name, ValueType: f.ValueType, AppliesTo: f.AppliesTo,
		Description: f.Description, Position: int(f.Position),
		Annotatable: f.Annotatable, CreatedAt: wire.ISO(f.CreatedAt), ArchivedAt: wire.ISOPtr(f.ArchivedAt),
	}
}

// NewFieldBody is the body of the create route.
type NewFieldBody struct {
	Name        string `json:"name" doc:"Name of the field, unique in the project (archived ones included), 1 to 80 characters after trimming."`
	ValueType   string `json:"valueType" enum:"number,like,text" doc:"number (0 to 1, 1 is best), like (like or dislike) or text; it cannot be changed."`
	AppliesTo   string `json:"appliesTo,omitempty" enum:"answer,conversation" doc:"What the field scores, an answer (the default) or a conversation; it cannot be changed."`
	Description string `json:"description,omitempty" maxLength:"500" doc:"What the field means."`
	Annotatable *bool  `json:"annotatable,omitempty" doc:"Whether people are offered the field when they score; true when omitted."`
}

// FieldPatchBody is the body of the update route: at least one field. The value type cannot be changed.
type FieldPatchBody struct {
	Description *string `json:"description,omitempty" maxLength:"500" doc:"What the field means."`
	Position    *int    `json:"position,omitempty" minimum:"0" maximum:"1000000" doc:"Place of the field in the list, lowest first."`
	Annotatable *bool   `json:"annotatable,omitempty" doc:"Whether people are offered the field when they score."`
}

type (
	listInput struct {
		ProjectID       string `path:"projectId" minLength:"1"`
		IncludeArchived bool   `query:"includeArchived" doc:"Also list the archived fields."`
	}
	createInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewFieldBody
	}
	fieldPath struct {
		ProjectID string `path:"projectId" minLength:"1"`
		ConfigID  string `path:"configId" minLength:"1" doc:"The score field: an id from listScoreConfigs."`
	}
	updateInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		ConfigID  string `path:"configId" minLength:"1" doc:"The score field: an id from listScoreConfigs."`
		Body      FieldPatchBody
	}
	listOutput  struct{ Body []FieldBody }
	fieldOutput struct{ Body FieldBody }
)

const fieldsPath = "/projects/{projectId}/score-configs"

func operation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Score fields"}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// Register declares the operations of the evals module on a.
func Register(a *api.API, s *Service) {
	registerList(a, s)
	registerChanges(a, s)
	registerArchive(a, s)
	registerScores(a, s)
}

func registerList(a *api.API, s *Service) {
	list := operation("listScoreConfigs", http.MethodGet, fieldsPath, "Score fields of a project",
		"In their order. Archived fields only with `includeArchived`.", apierr.NotFound)
	list.MCP = &api.MCP{Expose: true, Description: "Takes a project id from listProjects."}
	api.Register(a, list, guard.Can("score", "read"), func(ctx context.Context, t guard.Tenant, in *listInput) (*listOutput, error) {
		rows, err := s.ListFields(ctx, tenant.From(t), in.ProjectID, in.IncludeArchived)
		if err != nil {
			return nil, err
		}
		return &listOutput{Body: slicesx.Map(rows, toFieldBody)}, nil
	})
}

func registerChanges(a *api.API, s *Service) {
	api.Register(a, operation("createScoreConfig", http.MethodPost, fieldsPath, "Add a score field to a project",
		"409 `CONFLICT` when the name is in use, by an archived field too; 409 `LIMIT_EXCEEDED` at `score_fields.max`. Owner and admin.",
		apierr.NotFound, apierr.Conflict, apierr.LimitExceeded),
		guard.Can("score", "configure"), func(ctx context.Context, t guard.Tenant, in *createInput) (*fieldOutput, error) {
			f, err := s.CreateField(ctx, tenant.From(t), in.ProjectID, NewField{
				Name: in.Body.Name, ValueType: in.Body.ValueType, AppliesTo: in.Body.AppliesTo, Description: in.Body.Description,
				Annotatable: in.Body.Annotatable == nil || *in.Body.Annotatable,
			})
			if err != nil {
				return nil, err
			}
			return &fieldOutput{Body: toFieldBody(f)}, nil
		})
	api.Register(a, operation("updateScoreConfig", http.MethodPatch, fieldsPath+"/{configId}", "Change a score field",
		"Description, position and annotatable. The name, the value type and what the field applies to do not change. Owner and admin.", apierr.NotFound),
		guard.Can("score", "configure"), func(ctx context.Context, t guard.Tenant, in *updateInput) (*fieldOutput, error) {
			f, err := s.UpdateField(ctx, tenant.From(t), in.ProjectID, in.ConfigID,
				FieldPatch{Description: in.Body.Description, Position: in.Body.Position, Annotatable: in.Body.Annotatable})
			if err != nil {
				return nil, err
			}
			return &fieldOutput{Body: toFieldBody(f)}, nil
		})
}

// registerArchive declares the two operations that move a field out of the list and back.
func registerArchive(a *api.API, s *Service) {
	for _, move := range []struct {
		op  api.Operation
		run func(context.Context, tenant.Context, string, string) (ScoreConfig, error)
	}{
		{operation("archiveScoreConfig", http.MethodPost, fieldsPath+"/{configId}/archive", "Archive a score field",
			"The field leaves the list; its scores are kept and its name stays taken. Owner and admin.", apierr.NotFound), s.ArchiveField},
		{operation("restoreScoreConfig", http.MethodPost, fieldsPath+"/{configId}/restore", "Restore an archived score field",
			"409 `LIMIT_EXCEEDED` at `score_fields.max`. Owner and admin.", apierr.NotFound, apierr.LimitExceeded), s.RestoreField},
	} {
		api.Register(a, move.op, guard.Can("score", "configure"), func(ctx context.Context, t guard.Tenant, in *fieldPath) (*fieldOutput, error) {
			f, err := move.run(ctx, tenant.From(t), in.ProjectID, in.ConfigID)
			if err != nil {
				return nil, err
			}
			return &fieldOutput{Body: toFieldBody(f)}, nil
		})
	}
}
