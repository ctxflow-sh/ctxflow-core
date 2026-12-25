package records

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

type detailInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	// Source is the declared data source, empty when the record has none; it may hold a slash.
	Source string `query:"source" required:"true" maxLength:"4096" doc:"Data source of the record (source of listRecordVersions); empty when it has none."`
	ID     string `query:"id" required:"true" minLength:"1" maxLength:"4096" doc:"Id of the record (id of listRecordVersions)."`
	Cursor string `query:"cursor" minLength:"1" maxLength:"200" doc:"The versions.nextCursor of the previous page."`
	Limit  int32  `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Writes per page."`
}

// OperationView is the nearest HTTP, database or MCP call above a write. It is always null for now: it needs the
// operation views of the tool reads.
type OperationView analytics.OperationView

// WriteBody is a write of the record on the wire.
type WriteBody struct {
	Version    *string                      `json:"version" nullable:"true"`
	WrittenAt  string                       `json:"writtenAt"`
	Writer     string                       `json:"writer"`
	Status     *string                      `json:"status" nullable:"true" enum:"ok,failed"`
	Span       api.Nullable[trace.SpanLink] `json:"span"`
	Turn       api.Nullable[WriteTurn]      `json:"turn"`
	StepsAbove []Step                       `json:"stepsAbove"`
	StepsBelow []Step                       `json:"stepsBelow"`
	Call       api.Nullable[OperationView]  `json:"call"`
	Origin     api.Nullable[WriteOrigin]    `json:"origin"`
}

// VersionsBody is a page of the writes of a record on the wire.
type VersionsBody struct {
	Items      []WriteBody `json:"items"`
	NextCursor *string     `json:"nextCursor" nullable:"true" minLength:"1"`
}

// DetailBody is one record on the wire.
type DetailBody struct {
	EnvironmentID string `json:"environmentId"`
	// SourceID is `<source>/<id>`.
	SourceID string `json:"sourceId"`
	Source   string `json:"source"`
	ID       string `json:"id"`
	// Summary is null on every page after the first.
	Summary  api.Nullable[RecordSummary] `json:"summary"`
	Versions VersionsBody                `json:"versions"`
}

func toBody(d Detail) DetailBody {
	items := make([]WriteBody, len(d.Versions.Items))
	for i, w := range d.Versions.Items {
		items[i] = WriteBody{
			Version: w.Version, WrittenAt: w.WrittenAt, Writer: w.Writer, Status: w.Status, Span: api.NullableOf(w.Span),
			Turn: api.NullableOf(w.Turn), StepsAbove: w.StepsAbove, StepsBelow: w.StepsBelow, Origin: api.NullableOf(w.Origin),
		}
	}
	return DetailBody{
		EnvironmentID: d.EnvironmentID, SourceID: d.SourceID, Source: d.Source, ID: d.ID, Summary: api.NullableOf(d.Summary),
		Versions: VersionsBody{Items: items, NextCursor: d.Versions.NextCursor},
	}
}

type detailOutput struct{ Body DetailBody }

// Register declares the record reads on a.
func Register(a *api.API, s *Service) {
	api.Register(a, api.Operation{
		ID: "getRecordDetail", Method: http.MethodGet, Path: "/environments/{environmentId}/data/record", Tags: []string{"Data"},
		Summary: "One record: its writes and reads",
		Description: "Its latest facts, its writes newest first (version, writer, the turn and tool, the steps around the write and " +
			"the call that caused it) and the turns that read it. `source` and `id` name the record as stored. 404 when nothing " +
			"wrote or read it. Ids, versions and names only.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Can("environment", "read"),
		func(ctx context.Context, t guard.Tenant, in *detailInput) (*detailOutput, error) {
			d, err := s.Detail(ctx, tenant.From(t), in.EnvironmentID, Query{Source: in.Source, ID: in.ID, Cursor: in.Cursor, Limit: in.Limit})
			return &detailOutput{Body: toBody(d)}, err
		})
}
