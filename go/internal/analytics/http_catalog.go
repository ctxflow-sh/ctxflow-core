package analytics

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// catalogTag is the tag of the catalog reads.
const catalogTag = "Catalog"

// readProject is the permission of every read of a project.
var readProject = guard.Permissions{"project": {"read"}}

// CatalogFilter is the filter of a catalog read: an environment of the project and a window of the retrieval time
// (the time the retrieving span was received), `from` inclusive and `to` exclusive.
type CatalogFilter struct {
	ProjectID   string                  `path:"projectId" minLength:"1"`
	Environment api.Optional[string]    `query:"environment" minLength:"1" doc:"Only this environment of the project, by id."`
	From        api.Optional[time.Time] `query:"from" doc:"Only retrievals received at or after this time."`
	To          api.Optional[time.Time] `query:"to" doc:"Only retrievals received before this time."`
	PageQuery
}

// CatalogDocumentsInput is the filter of a documents read and, optionally, the one document it asks for.
type CatalogDocumentsInput struct {
	CatalogFilter
	Source api.Optional[string] `query:"source" minLength:"1" maxLength:"4096" doc:"Only the document with this source id."`
}

// CatalogChunksInput is the filter of a chunks read and the document it asks for.
type CatalogChunksInput struct {
	CatalogFilter
	Source        api.Optional[string] `query:"source" minLength:"1" maxLength:"4096" doc:"The document: a sourceId from listCatalogDocuments."`
	UnknownSource api.Optional[bool]   `query:"unknownSource" doc:"True for the chunks with no source id, instead of source."`
}

type (
	catalogDocumentsOutput struct{ Body CatalogDocumentsBody }
	catalogChunksOutput    struct{ Body CatalogChunksBody }
)

func (f CatalogFilter) query() CatalogQuery {
	q := CatalogQuery{Environment: optionalText(f.Environment), Page: f.page()}
	if f.From.IsSet {
		q.From = &f.From.Value
	}
	if f.To.IsSet {
		q.To = &f.To.Value
	}
	return q
}

// document is the source the chunks are asked for (nil for the unknown source); exactly one of `source` and
// `unknownSource=true` must be given.
func (in CatalogChunksInput) document() (*string, error) {
	if in.Source.IsSet == (in.UnknownSource.IsSet && in.UnknownSource.Value) {
		return nil, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: "Pass either source or unknownSource=true"}})
	}
	return optionalText(in.Source), nil
}

func registerCatalog(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "listCatalogDocuments", Method: http.MethodGet, Path: "/projects/{projectId}/catalog/documents", Tags: []string{catalogTag},
		Summary: "Documents the agents retrieved in a project",
		Description: "Grouped by declared `source_id`, most retrieved first. Items with no `source_id` form one row with `sourceId: null`, sorted last on the " +
			"last page. With `source`, only the row of that document. Only ids, versions and counts: never content.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true},
		Errors: []apierr.Code{apierr.NotFound, apierr.Validation},
	}, guard.Permission(readProject), func(ctx context.Context, t guard.Tenant, in *CatalogDocumentsInput) (*catalogDocumentsOutput, error) {
		q := in.query()
		q.Source = optionalText(in.Source)
		out, err := svc.CatalogDocuments(ctx, tenant.From(t), in.ProjectID, q)
		return &catalogDocumentsOutput{Body: catalogDocumentsBody(out)}, err
	})
	api.Register(a, api.Operation{
		ID: "listCatalogChunks", Method: http.MethodGet, Path: "/projects/{projectId}/catalog/chunks", Tags: []string{catalogTag},
		Summary: "Chunks of one document of the catalog",
		Description: "Most retrieved first. The document is `source` (a declared `source_id`) or `unknownSource=true` for the items that declared none. " +
			"`retrieved` counts the turns in which a search or a step gave the chunk; a discard counts in `filteredOut` only in those turns, once per turn, when a reranker, filter or decision step reported receiving the chunk and did not pass it on. Never content.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP:    &api.MCP{Expose: true, Description: "Takes a `source` id from listCatalogDocuments."},
		Errors: []apierr.Code{apierr.NotFound, apierr.Validation},
	}, guard.Permission(readProject), func(ctx context.Context, t guard.Tenant, in *CatalogChunksInput) (*catalogChunksOutput, error) {
		source, err := in.document()
		if err != nil {
			return nil, err
		}
		out, err := svc.CatalogChunks(ctx, tenant.From(t), in.ProjectID, in.query(), source)
		return &catalogChunksOutput{Body: catalogChunksBody(out)}, err
	})
}
