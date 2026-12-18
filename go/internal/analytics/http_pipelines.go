package analytics

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const pipelinesTag = "Pipelines"

// RunPath is the path of a read of one pipeline run.
type RunPath struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	RunRef        string `path:"runRef" minLength:"1" maxLength:"256"`
}

type pipelinesInput struct {
	EnvironmentPath
	RangeQuery
	Agent        string `query:"agent" minLength:"1" maxLength:"1024"`
	Status       string `query:"status" enum:"failed,ok"`
	Q            string `query:"q" minLength:"1" maxLength:"400"`
	Name         string `query:"name" minLength:"1" maxLength:"400"`
	Worker       string `query:"worker" minLength:"1" maxLength:"400"`
	Step         string `query:"step" minLength:"1" maxLength:"400"`
	ArtifactKind string `query:"artifactKind" minLength:"1" maxLength:"400"`
	ArtifactRef  string `query:"artifactRef" minLength:"1" maxLength:"400"`
	GroupBy      string `query:"groupBy" enum:"name,worker,status,day"`
	Group        string `query:"group" maxLength:"400"`
	TZ           string `query:"tz" maxLength:"64"`
	Cursor       string `query:"cursor" minLength:"1" maxLength:"400"`
	Limit        int    `query:"limit" minimum:"1" maximum:"50" default:"20"`
}

type pipelinesOutput struct {
	Body api.Either[PipelineRunPage, PipelineGroupPage]
}
type pipelineFacetsOutput struct{ Body PipelineFacets }
type pipelineRunInput struct{ RunPath }
type pipelineRunOutput struct{ Body PipelineRunDetail }
type pipelineGraphOutput struct{ Body PipelineRunGraph }

type runItemsInput struct {
	RunPath
	Kind   string `query:"kind" minLength:"1" maxLength:"400"`
	Edge   string `query:"edge" minLength:"1" maxLength:"400"`
	Step   string `query:"step" minLength:"1" maxLength:"400"`
	Cursor string `query:"cursor" minLength:"1" maxLength:"400"`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}
type runItemsOutput struct{ Body RunItemsPage }

type runItemPathInput struct {
	RunPath
	Kind    string `query:"kind" required:"true" maxLength:"400"`
	Ref     string `query:"ref" required:"true" minLength:"1" maxLength:"400"`
	Version string `query:"version" maxLength:"400"`
}
type runItemPathOutput struct{ Body RunItemPath }

func (in *pipelinesInput) check() error {
	if err := in.checkOrder(); err != nil {
		return err
	}
	if (in.ArtifactKind == "") != (in.ArtifactRef == "") {
		return validationAt("artifactKind", "artifactKind and artifactRef go together")
	}
	if in.Group != "" && in.GroupBy == "" {
		return validationAt("group", "group needs groupBy")
	}
	if _, ok := zoneOf(in.TZ); !ok {
		return validationAt("tz", "Unknown time zone")
	}
	return nil
}

func (in *pipelinesInput) query() PipelinesQuery {
	return PipelinesQuery{Range: in.window(), Status: in.Status, Q: in.Q, Name: in.Name, Worker: in.Worker, Step: in.Step,
		ArtifactKind: in.ArtifactKind, ArtifactRef: in.ArtifactRef, GroupBy: in.GroupBy, Group: in.Group, TZ: in.TZ,
		Cursor: in.Cursor, Limit: in.Limit}
}

func registerPipeline[I, O any](a *api.API, id, path, summary, description string, mcp bool, h func(context.Context, guard.Tenant, *I) (*O, error)) {
	api.Register(a, api.Operation{
		ID: id, Method: http.MethodGet, Path: "/environments/{environmentId}/pipelines" + path, Tags: []string{pipelinesTag},
		Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: mcp},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), h)
}

func registerPipelines(a *api.API, svc *Service) {
	registerPipeline(a, "listPipelineRuns", "", "Pipeline runs of an environment",
		"Newest first (keyset on start time and ref): the runs the application declared and the steps of a trace with none. `from` and `to` bound the start of the run; "+
			"`status`, `q`, `name`, `worker`, `step` and the artifact filter narrow it. With `groupBy` it returns the groups, and with a `group` as well the runs of that group. "+
			"`instrumented` is false when the environment has no step at all.", true,
		func(ctx context.Context, t guard.Tenant, in *pipelinesInput) (*pipelinesOutput, error) {
			if err := in.check(); err != nil {
				return nil, err
			}
			runs, groups, err := svc.PipelineRuns(ctx, ctxOf(t), in.EnvironmentID, in.query())
			if err != nil {
				return nil, err
			}
			return &pipelinesOutput{Body: api.Either[PipelineRunPage, PipelineGroupPage]{A: runs, B: groups}}, nil
		})
	registerPipeline(a, "getPipelineFacets", "/facets", "Values the pipeline filters offer",
		"Pipeline names, workers, step names and artifact kinds of the environment, for the filter pickers.", false,
		func(ctx context.Context, t guard.Tenant, in *EnvironmentPath) (*pipelineFacetsOutput, error) {
			out, err := svc.PipelineFacets(ctx, ctxOf(t), in.EnvironmentID)
			return &pipelineFacetsOutput{Body: out}, err
		})
	registerPipeline(a, "getPipelineRun", "/{runRef}", "One pipeline run with its steps",
		"The run with its child runs and its steps (names, status, counts, turns and calls).", true,
		func(ctx context.Context, t guard.Tenant, in *pipelineRunInput) (*pipelineRunOutput, error) {
			out, err := svc.PipelineRun(ctx, ctxOf(t), in.EnvironmentID, in.RunRef)
			return &pipelineRunOutput{Body: out}, err
		})
	registerPipeline(a, "getPipelineRunGraph", "/{runRef}/graph", "Step graph of a pipeline run",
		"One node per step name of the run (with its parent step, executions and failures) and the edges between them: `data` where an item that one step outputs is taken as input by another, "+
			"`order` between siblings with no data between them.", false,
		func(ctx context.Context, t guard.Tenant, in *pipelineRunInput) (*pipelineGraphOutput, error) {
			out, err := svc.PipelineRunGraph(ctx, ctxOf(t), in.EnvironmentID, in.RunRef)
			return &pipelineGraphOutput{Body: out}, err
		})
	registerPipeline(a, "listPipelineRunItems", "/{runRef}/items", "Items a pipeline run generated",
		"The distinct items the steps of the run name (pages, sections, chunks, records...), by kind, ref and version (keyset), with the steps that output and take each. "+
			"`kind`, `edge` (an edge id of the graph) and `step` (a node id) narrow the page; `kinds` counts the whole run.", false,
		func(ctx context.Context, t guard.Tenant, in *runItemsInput) (*runItemsOutput, error) {
			out, err := svc.PipelineRunItems(ctx, ctxOf(t), in.EnvironmentID, in.RunRef,
				RunItemsQuery{Kind: in.Kind, Edge: in.Edge, Step: in.Step, Cursor: in.Cursor, Limit: in.Limit})
			return &runItemsOutput{Body: out}, err
		})
	registerPipeline(a, "getPipelineRunItemPath", "/{runRef}/items/path", "Path of one item through the steps of a run",
		"The lineage of one item inside the run, both ways: the items it derives from and the items derived from it, with the nodes, edges and step executions on the path "+
			"and where the path stops with no step that takes the item.", false,
		func(ctx context.Context, t guard.Tenant, in *runItemPathInput) (*runItemPathOutput, error) {
			out, err := svc.PipelineRunItemPath(ctx, ctxOf(t), in.EnvironmentID, in.RunRef, in.Kind, in.Ref, optText(in.Version))
			return &runItemPathOutput{Body: out}, err
		})
}
