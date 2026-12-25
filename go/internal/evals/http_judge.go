package evals

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// PromptVersionBody is one stored text of the prompt of an evaluator.
type PromptVersionBody struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	// Source is "ctxflow" for a built-in text and "project" for one a person wrote.
	Source       string  `json:"source" enum:"ctxflow,project"`
	Instructions string  `json:"instructions"`
	CreatedBy    *string `json:"createdBy" nullable:"true"`
	CreatedAt    string  `json:"createdAt" format:"date-time"`
}

func sourceOf(createdBy *string) string {
	if createdBy == nil {
		return promptBuiltIn
	}
	return promptProject
}

func toVersionBody(v PromptVersion) PromptVersionBody {
	return PromptVersionBody{
		ID: v.ID, Version: v.Version, Source: sourceOf(v.CreatedBy), Instructions: v.Instructions, CreatedBy: v.CreatedBy,
		CreatedAt: wire.ISO(v.CreatedAt),
	}
}

// EvaluatorBody is an evaluator: it has a model fill one score field.
type EvaluatorBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// BuiltIn is true for an evaluator that has a ctxflow prompt to go back to.
	BuiltIn bool `json:"builtIn"`
	// FieldID is null while the field of a built-in evaluator does not exist: its first run creates it.
	FieldID       *string `json:"fieldId" nullable:"true"`
	Field         string  `json:"field"`
	ValueType     string  `json:"valueType" enum:"number,like,text"`
	FieldArchived bool    `json:"fieldArchived"`
	// PromptSource says whose prompt is in use; Instructions is its text.
	PromptSource string `json:"promptSource" enum:"ctxflow,project"`
	Instructions string `json:"instructions"`
	// Version is the version of the project's prompt in use; absent for the ctxflow prompt.
	Version *PromptVersionBody `json:"version,omitempty"`
	// DefaultConnectionID and DefaultModel are what a run is offered; both null when none was set. A model with a null
	// connection is a default whose connection was deleted: it is not used.
	DefaultConnectionID *string `json:"defaultConnectionId" nullable:"true"`
	DefaultModel        *string `json:"defaultModel" nullable:"true"`
}

func toEvaluatorBody(v EvaluatorView) EvaluatorBody {
	out := EvaluatorBody{
		ID: v.ID, Name: v.Name, BuiltIn: v.BuiltIn, FieldID: ptrx.NilIfZero(v.FieldID), Field: v.FieldName,
		ValueType: v.FieldType, FieldArchived: v.FieldArchived, PromptSource: promptBuiltIn, Instructions: v.Instructions,
		DefaultConnectionID: v.Default.ConnectionID, DefaultModel: v.Default.Model,
	}
	if v.Version != nil {
		body := toVersionBody(*v.Version)
		out.Version, out.PromptSource = &body, promptProject
	}
	return out
}

// NewEvaluatorBody is the body of the create route.
type NewEvaluatorBody struct {
	Name         string `json:"name" doc:"Name of the evaluator, unique in the project, 1 to 80 characters after trimming."`
	FieldID      string `json:"fieldId" minLength:"1" doc:"The field it fills, an active number or like field of answers: an id from listScoreConfigs."`
	Instructions string `json:"instructions" maxLength:"32768" doc:"The prompt of the judge; it needs {{answer}}."`
}

// PromptBody is the body of the edit route.
type PromptBody struct {
	Instructions string `json:"instructions" maxLength:"32768" doc:"The new prompt, with {{answer}}; empty goes back to the built-in one of a built-in evaluator."`
}

// DefaultModelBody is the body of the default-model route; two empty texts remove the default.
type DefaultModelBody struct {
	ConnectionID string `json:"connectionId" doc:"A connection from listLlmConnections; empty, with an empty model, removes the default."`
	Model        string `json:"model" maxLength:"200" doc:"Name of the model, such as one from listLlmConnectionModels; empty, with an empty connectionId, removes the default."`
}

// RunFilterBody is which turns a run judges.
type RunFilterBody struct {
	// From and To bound the start of the turns; without them the last 7 days.
	From string `json:"from,omitempty" format:"date-time"`
	To   string `json:"to,omitempty" format:"date-time"`
	// Agent keeps the turns of one agent.
	Agent string `json:"agent,omitempty" maxLength:"1024"`
	// OnlyUnscored leaves out the turns that already have a score of the field.
	OnlyUnscored bool `json:"onlyUnscored,omitempty"`
	// Limit is the most turns, the newest ones; without it the most a run may take.
	Limit int `json:"limit,omitempty" minimum:"1"`
}

func (b RunFilterBody) filter() RunFilter {
	// The contract has checked the format: a value that does not parse is one that was not given.
	from, _ := time.Parse(time.RFC3339, b.From)
	to, _ := time.Parse(time.RFC3339, b.To)
	return RunFilter{From: from, To: to, Agent: b.Agent, OnlyUnscored: b.OnlyUnscored, Limit: b.Limit}
}

// EstimateRequestBody asks what a run would do.
type EstimateRequestBody struct {
	EvaluatorID string        `json:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
	Filter      RunFilterBody `json:"filter" doc:"Which turns the run would judge."`
}

// ReasonCountBody is the turns skipped or failed for one reason.
type ReasonCountBody struct {
	Status string `json:"status" enum:"skipped,failed"`
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}

func toReasonBody(r ReasonCount) ReasonCountBody { return ReasonCountBody(r) }

// EstimateBody is what a run of a filter would do.
type EstimateBody struct {
	// Matching is the turns of the window before the other filters and the limit.
	Matching int64 `json:"matching"`
	// Turns is the turns the run would take, and Examined the ones read: the skipped turns and the tokens are scaled
	// from them when Examined is lower.
	Turns    int               `json:"turns"`
	Examined int               `json:"examined"`
	MaxTurns int               `json:"maxTurns"`
	Skipped  []ReasonCountBody `json:"skipped" nullable:"false"`
	// InputTokens is approximate: a quarter of the bytes of the whole requests, the schema of the answer included, as sent
	// to an OpenAI-compatible server (the other providers get a little less). Second calls, such as the repeat after an
	// answer that does not match, are not counted.
	InputTokens int64 `json:"inputTokens"`
	// Partial is true when the window holds more than one request reads: matching and turns count its newest turns only.
	Partial bool `json:"partial"`
}

// PreviewRequestBody asks for the prompt of one turn.
type PreviewRequestBody struct {
	EvaluatorID  string  `json:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
	TurnRef      string  `json:"turnRef" minLength:"1" maxLength:"128" doc:"The turn: a ref from listConversationTurns."`
	Instructions *string `json:"instructions,omitempty" maxLength:"32768" doc:"A prompt to try without saving it; omit for the one in use, empty for the built-in one of a built-in evaluator."`
}

// PreviewBody is the prompt of a turn as a model would get it.
type PreviewBody struct {
	// Prompt is null when the turn would be skipped.
	Prompt     *string `json:"prompt" nullable:"true"`
	SkipReason *string `json:"skipReason" nullable:"true"`
	// InputTokens is approximate: a quarter of the bytes of the whole request, the schema of the answer included, as sent
	// to an OpenAI-compatible server (the other providers get a little less). Second calls are not counted.
	InputTokens int64 `json:"inputTokens"`
}

// NewRunBody launches a run.
type NewRunBody struct {
	EvaluatorID              string         `json:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
	ConnectionID             string         `json:"connectionId" minLength:"1" doc:"The connection to call: an id from listLlmConnections."`
	Model                    string         `json:"model" minLength:"1" maxLength:"200" doc:"The model that judges (listLlmConnectionModels)."`
	Filter                   RunFilterBody  `json:"filter" doc:"Which turns the run judges."`
	ExpectedEvaluatorVersion api.Maybe[int] `json:"expectedEvaluatorVersion,omitempty" doc:"The prompt version you saw, null for the built-in one: another one in use is a 409; omit to skip the check."`
	ExpectedBaseURL          *string        `json:"expectedBaseUrl,omitempty" maxLength:"2048" doc:"The baseUrl of the connection you saw: another one is a 409; omit to skip the check."`
}

func (b NewRunBody) expected() Expected {
	out := Expected{BaseURL: b.ExpectedBaseURL}
	if b.ExpectedEvaluatorVersion.Set {
		out.Version = &b.ExpectedEvaluatorVersion.Value
	}
	return out
}

// RunFilterView is the filter a run was launched with.
type RunFilterView struct {
	From         string  `json:"from" format:"date-time"`
	To           string  `json:"to" format:"date-time"`
	Agent        *string `json:"agent" nullable:"true"`
	OnlyUnscored bool    `json:"onlyUnscored"`
	Limit        int     `json:"limit"`
}

// RunBody is a run and the state of its turns.
type RunBody struct {
	ID            string `json:"id"`
	EvaluatorID   string `json:"evaluatorId"`
	EvaluatorName string `json:"evaluatorName"`
	// Version is the prompt the run uses, with its exact text.
	Version        PromptVersionBody `json:"version"`
	ConnectionID   *string           `json:"connectionId" nullable:"true"`
	ConnectionName *string           `json:"connectionName" nullable:"true"`
	Model          string            `json:"model"`
	Filter         RunFilterView     `json:"filter"`
	Status         string            `json:"status" enum:"queued,running,completed,cancelled,failed"`
	// StopReason is why a failed run stopped.
	StopReason   *string           `json:"stopReason" nullable:"true"`
	RequestedBy  *string           `json:"requestedBy" nullable:"true"`
	CreatedAt    string            `json:"createdAt" format:"date-time"`
	FinishedAt   *string           `json:"finishedAt" nullable:"true" format:"date-time"`
	Total        int64             `json:"total"`
	Pending      int64             `json:"pending"`
	Scored       int64             `json:"scored"`
	Skipped      int64             `json:"skipped"`
	Failed       int64             `json:"failed"`
	Reasons      []ReasonCountBody `json:"reasons" nullable:"false"`
	InputTokens  int64             `json:"inputTokens"`
	OutputTokens int64             `json:"outputTokens"`
}

func toRunBody(r Run) RunBody {
	n := r.Counts
	return RunBody{
		ID: r.ID, EvaluatorID: r.EvaluatorID, EvaluatorName: r.EvaluatorName, Version: toVersionBody(r.Version),
		ConnectionID: r.ConnectionID, ConnectionName: r.ConnectionName, Model: r.Model,
		Filter: RunFilterView{
			From: wire.ISO(r.Filter.From), To: wire.ISO(r.Filter.To), Agent: ptrx.NilIfZero(r.Filter.Agent),
			OnlyUnscored: r.Filter.OnlyUnscored, Limit: r.Filter.Limit,
		},
		Status: r.Status, StopReason: ptrx.NilIfZero(r.StopReason), RequestedBy: r.RequestedBy, CreatedAt: wire.ISO(r.CreatedAt),
		FinishedAt: wire.ISOPtr(r.FinishedAt), Total: n.Total, Pending: n.Pending, Scored: n.Scored, Skipped: n.Skipped,
		Failed: n.Failed, Reasons: slicesx.Map(n.Reasons, toReasonBody), InputTokens: n.InputTokens, OutputTokens: n.OutputTokens,
	}
}

// RunPageBody is a page of runs.
type RunPageBody struct {
	Items      []RunBody `json:"items" nullable:"false"`
	NextCursor *string   `json:"nextCursor" nullable:"true"`
}

// RunItemBody is one turn of a run.
type RunItemBody struct {
	TraceID string `json:"traceId"`
	Status  string `json:"status" enum:"pending,running,scored,skipped,failed"`
	// Reason says why a turn was skipped or failed, or why a pending one is tried again.
	Reason       *string `json:"reason" nullable:"true"`
	Attempts     int     `json:"attempts"`
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
}

func toRunItemBody(i RunItem) RunItemBody {
	return RunItemBody{
		TraceID: i.TraceID, Status: i.Status, Reason: ptrx.NilIfZero(i.Reason), Attempts: i.Attempts,
		InputTokens: i.InputTokens, OutputTokens: i.OutputTokens,
	}
}

// RunItemPageBody is a page of the turns of a run.
type RunItemPageBody struct {
	Items      []RunItemBody `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}

type (
	evaluatorsInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
	}
	evaluatorPath struct {
		ProjectID   string `path:"projectId" minLength:"1"`
		EvaluatorID string `path:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
	}
	createEvaluatorInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewEvaluatorBody
	}
	editEvaluatorInput struct {
		ProjectID   string `path:"projectId" minLength:"1"`
		EvaluatorID string `path:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
		Body        PromptBody
	}
	defaultModelInput struct {
		ProjectID   string `path:"projectId" minLength:"1"`
		EvaluatorID string `path:"evaluatorId" minLength:"1" doc:"The evaluator: an id from listEvaluators."`
		Body        DefaultModelBody
	}
	evaluatorsOutput struct{ Body []EvaluatorBody }
	evaluatorOutput  struct{ Body EvaluatorBody }
	versionsOutput   struct{ Body []PromptVersionBody }
	estimateInput    struct {
		EnvironmentPath
		Body EstimateRequestBody
	}
	previewInput struct {
		EnvironmentPath
		Body PreviewRequestBody
	}
	newRunInput struct {
		EnvironmentPath
		Body NewRunBody
	}
	listRunsInput struct {
		EnvironmentPath
		Cursor string `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page."`
		Limit  int    `query:"limit" default:"20" minimum:"1" maximum:"100" doc:"Runs per page."`
	}
	runPath struct {
		EnvironmentPath
		RunID string `path:"runId" minLength:"1" doc:"The run: an id from listEvaluatorRuns."`
	}
	listItemsInput struct {
		EnvironmentPath
		RunID  string `path:"runId" minLength:"1" doc:"The run: an id from listEvaluatorRuns."`
		Status string `query:"status" enum:"pending,scored,skipped,failed" doc:"Only turns with this status."`
		Cursor string `query:"cursor" minLength:"1" maxLength:"256" doc:"The nextCursor of the previous page."`
		Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Turns per page."`
	}
	estimateOutput struct{ Body EstimateBody }
	previewOutput  struct{ Body PreviewBody }
	runOutput      struct{ Body RunBody }
	runPageOutput  struct{ Body RunPageBody }
	itemPageOutput struct{ Body RunItemPageBody }
)

const (
	evaluatorsPath = "/projects/{projectId}/evaluators"
	runsPath       = "/projects/{projectId}/environments/{environmentId}/evaluator-runs"
	evaluatorRes   = "evaluator"
)

func evaluatorOperation(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	op := operation(id, method, path, summary, description, errs...)
	op.Tags = []string{"Evaluators"}
	return op
}

// readable is an operation that the MCP server offers too.
func readable(op api.Operation) api.Operation {
	op.MCP = &api.MCP{Expose: true}
	return op
}

// RegisterJudge declares the operations of the evaluators and their runs on a.
func RegisterJudge(a *api.API, j *Judge) {
	registerEvaluators(a, j.svc)
	registerEvaluatorChanges(a, j.svc)
	registerDefaultModel(a, j.svc)
	registerPlanning(a, j)
	registerRuns(a, j)
	registerRunReads(a, j)
}

func registerEvaluators(a *api.API, s *Service) {
	list := func(ctx context.Context, t guard.Tenant, in *evaluatorsInput) (*evaluatorsOutput, error) {
		rows, err := s.ListEvaluators(ctx, tenant.From(t), in.ProjectID)
		return &evaluatorsOutput{Body: slicesx.Map(rows, toEvaluatorBody)}, err
	}
	api.Register(a, readable(evaluatorOperation("listEvaluators", http.MethodGet, evaluatorsPath, "Evaluators of a project",
		"Each with the field it fills and the prompt it uses now.", apierr.NotFound)).
		Columns("id", "name", "field", "valueType", "version.version", "defaultModel", "builtIn"), guard.Can(evaluatorRes, "read"), list)
	versionsOf := func(ctx context.Context, t guard.Tenant, in *evaluatorPath) (*versionsOutput, error) {
		rows, err := s.ListPromptVersions(ctx, tenant.From(t), in.ProjectID, in.EvaluatorID)
		return &versionsOutput{Body: slicesx.Map(rows, toVersionBody)}, err
	}
	api.Register(a, readable(evaluatorOperation("listEvaluatorVersions", http.MethodGet, evaluatorsPath+"/{evaluatorId}/versions",
		"Prompt versions of an evaluator", "Newest first.", apierr.NotFound)), guard.Can(evaluatorRes, "read"), versionsOf)
}

// answerEvaluator is the response with one evaluator, or the failure of the use case.
func answerEvaluator(v EvaluatorView, err error) (*evaluatorOutput, error) {
	if err != nil {
		return nil, err
	}
	return &evaluatorOutput{Body: toEvaluatorBody(v)}, nil
}

func registerEvaluatorChanges(a *api.API, s *Service) {
	api.Register(a, evaluatorOperation("createEvaluator", http.MethodPost, evaluatorsPath, "Add an evaluator",
		"For a number or like field. The prompt needs `{{answer}}` and may use `{{question}}`, `{{context}}`, `{{tools}}`, "+
			"`{{field}}` and `{{values}}`. 409 `CONFLICT` when the name is in use. Owner and admin.", apierr.NotFound, apierr.Conflict),
		guard.Can(evaluatorRes, "configure"), func(ctx context.Context, t guard.Tenant, in *createEvaluatorInput) (*evaluatorOutput, error) {
			return answerEvaluator(s.CreateEvaluator(ctx, tenant.From(t), in.ProjectID, NewEvaluator(in.Body)))
		})
	api.Register(a, evaluatorOperation("updateEvaluator", http.MethodPatch, evaluatorsPath+"/{evaluatorId}", "Change the prompt of an evaluator",
		"A new text is stored as a new version. Empty goes back to the ctxflow prompt of a built-in evaluator. Owner and admin.",
		apierr.NotFound),
		guard.Can(evaluatorRes, "configure"), func(ctx context.Context, t guard.Tenant, in *editEvaluatorInput) (*evaluatorOutput, error) {
			return answerEvaluator(s.EditPrompt(ctx, tenant.From(t), in.ProjectID, in.EvaluatorID, in.Body.Instructions))
		})
}

// registerDefaultModel declares the change of the model a run of an evaluator is offered.
func registerDefaultModel(a *api.API, s *Service) {
	api.Register(a, evaluatorOperation("setEvaluatorDefaultModel", http.MethodPut, evaluatorsPath+"/{evaluatorId}/default-model",
		"Set the default model of an evaluator", "The connection and the model a run is offered; a run can use others. Two "+
			"empty texts remove the default. Deleting the connection removes it too. Owner and admin.", apierr.NotFound),
		guard.Can(evaluatorRes, "configure"), func(ctx context.Context, t guard.Tenant, in *defaultModelInput) (*evaluatorOutput, error) {
			return answerEvaluator(s.SetDefaultModel(ctx, tenant.From(t), in.ProjectID, in.EvaluatorID, in.Body.ConnectionID, in.Body.Model))
		})
}

// registerPlanning declares what is asked before a run: an estimate and the prompt of one turn.
func registerPlanning(a *api.API, j *Judge) {
	api.Register(a, evaluatorOperation("estimateEvaluatorRun", http.MethodPost, runsPath+"/estimate", "Estimate a run",
		"The turns a run would take, how many it would skip and why, and the approximate input tokens. Calls no model. "+
			"409 `LIMIT_EXCEEDED` for a `limit` above `eval_run_turns.max`.", apierr.NotFound, apierr.LimitExceeded),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *estimateInput) (*estimateOutput, error) {
			e, err := j.Estimate(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Body.EvaluatorID, in.Body.Filter.filter())
			if err != nil {
				return nil, err
			}
			return &estimateOutput{Body: EstimateBody{
				Matching: e.Matching, Turns: e.Turns, Examined: e.Examined, MaxTurns: e.MaxTurns,
				Skipped: slicesx.Map(e.Skipped, toReasonBody), InputTokens: e.InputTokens, Partial: e.Partial,
			}}, nil
		})
	api.Register(a, evaluatorOperation("previewEvaluatorPrompt", http.MethodPost, runsPath+"/preview", "The prompt of one turn",
		"The prompt with the data of the turn, as a model would get it. Calls no model.", apierr.NotFound),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *previewInput) (*previewOutput, error) {
			p, err := j.PreviewPrompt(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Body.EvaluatorID, in.Body.TurnRef,
				in.Body.Instructions)
			if err != nil {
				return nil, err
			}
			return &previewOutput{Body: PreviewBody{
				Prompt: ptrx.NilIfZero(p.Prompt), SkipReason: ptrx.NilIfZero(p.SkipReason), InputTokens: p.InputTokens,
			}}, nil
		})
}

// answerRun is the response with one run, or the failure of the use case.
func answerRun(r Run, err error) (*runOutput, error) {
	if err != nil {
		return nil, err
	}
	return &runOutput{Body: toRunBody(r)}, nil
}

func registerRuns(a *api.API, j *Judge) {
	launch := evaluatorOperation("createEvaluatorRun", http.MethodPost, runsPath, "Launch a run",
		"Judges the newest turns of the filter with the key of the connection, in the background. The turns are fixed now. "+
			"Runs of an environment go one after another. 409 `CONFLICT` when the project stores no text; 409 `LIMIT_EXCEEDED` "+
			"for a `limit` above `eval_run_turns.max`; 409 `CONFLICT` when the prompt version or the address of the connection "+
			"is not the expected one. A run keeps its prompt version. It does not keep the address: the turns not yet sent go "+
			"to the address the connection has when they are sent.", apierr.NotFound, apierr.Conflict, apierr.LimitExceeded)
	launch.SuccessStatus = http.StatusCreated
	api.Register(a, launch, guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *newRunInput) (*runOutput, error) {
		b := in.Body
		return answerRun(j.Launch(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, NewRun{
			EvaluatorID: b.EvaluatorID, ConnectionID: b.ConnectionID, Model: b.Model, Filter: b.Filter.filter(),
			Expected: b.expected(),
		}))
	})
	api.Register(a, evaluatorOperation("cancelEvaluatorRun", http.MethodPost, runsPath+"/{runId}/cancel", "Stop a run",
		"The scores already saved stay. A finished run is returned as it is.", apierr.NotFound),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *runPath) (*runOutput, error) {
			return answerRun(j.Cancel(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.RunID))
		})
}

func registerRunReads(a *api.API, j *Judge) {
	api.Register(a, readable(evaluatorOperation("listEvaluatorRuns", http.MethodGet, runsPath, "Runs of an environment",
		"Newest first, paged with a cursor.", apierr.NotFound)).
		Columns("id", "evaluatorName", "model", "status", "scored", "skipped", "failed", "createdAt"),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *listRunsInput) (*runPageOutput, error) {
			page, err := j.List(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Cursor, in.Limit)
			if err != nil {
				return nil, err
			}
			return &runPageOutput{Body: RunPageBody{Items: slicesx.Map(page.Items, toRunBody), NextCursor: page.NextCursor}}, nil
		})
	api.Register(a, readable(evaluatorOperation("getEvaluatorRun", http.MethodGet, runsPath+"/{runId}", "One run and its progress",
		"", apierr.NotFound)),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *runPath) (*runOutput, error) {
			return answerRun(j.Get(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.RunID))
		})
	api.Register(a, readable(evaluatorOperation("listEvaluatorRunItems", http.MethodGet, runsPath+"/{runId}/items", "Turns of a run",
		"By trace id, paged with a cursor. Turns under a pending erasure are not listed.", apierr.NotFound)),
		guard.Can(evaluatorRes, "run"), func(ctx context.Context, t guard.Tenant, in *listItemsInput) (*itemPageOutput, error) {
			page, err := j.Items(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.RunID, in.Status, in.Cursor, in.Limit)
			if err != nil {
				return nil, err
			}
			return &itemPageOutput{Body: RunItemPageBody{Items: slicesx.Map(page.Items, toRunItemBody), NextCursor: page.NextCursor}}, nil
		})
}
