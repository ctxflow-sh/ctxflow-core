package analytics

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const (
	dataTag         = "Data"
	environmentsTag = "Environments"
)

// readEnvironment is the permission of every read of an environment.
var readEnvironment = guard.Permissions{"environment": {"read"}}

// EnvironmentPath is the path of a read of one environment.
type EnvironmentPath struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

// RangeQuery is the window of a view: `from` inclusive, `to` exclusive. A missing bound is filled by Service.orderedRange
// or Service.cappedRange, before the checks: see rangeOf.
type RangeQuery struct {
	From      time.Time `query:"from" doc:"Start of the time window, inclusive; by default 24 hours before to."`
	To        time.Time `query:"to" doc:"End of the time window, exclusive; by default now."`
	defaulted bool
}

// PageQuery is the paging of a list: an opaque cursor from the previous page's `nextCursor`, and the page size.
type PageQuery struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Items per page."`
	Cursor string `query:"cursor" minLength:"1" maxLength:"232" doc:"The nextCursor of the previous page."`
}

func (p PageQuery) page() Page { return Page(p) }

type dataViewInput struct {
	EnvironmentPath
	RangeQuery
}

type sourcesInput struct {
	EnvironmentPath
	RangeQuery
	PageQuery
}

type neverRetrievedInput struct {
	EnvironmentPath
	RangeQuery
	PageQuery
	Level string `query:"level" enum:"documents,chunks" default:"documents" doc:"One row per document or per chunk."`
}

type recordVersionsInput struct {
	EnvironmentPath
	RangeQuery
	PageQuery
	Source string `query:"source" minLength:"1" maxLength:"4096" doc:"Only records of this data source."`
}

type (
	indexHealthOutput     struct{ Body IndexHealthBody }
	sourceFreshnessOutput struct{ Body SourceFreshnessBody }
	recordsReadOutput     struct{ Body RecordsRead }
	recordVersionsOutput  struct{ Body RecordVersionsPage }
	deliveredOutput       struct{ Body DeliveredBody }
	neverRetrievedOutput  struct{ Body NeverRetrievedBody }
)

// ctxOf is the context of a caller as the service takes it.
func ctxOf(t guard.Tenant) tenant.Context {
	return tenant.Context{TenantID: t.TenantID, ProjectID: t.ProjectID}
}

// orderedRange resolves the window of a read (see rangeOf) and refuses it when `from` is not before `to`. cursor, when the
// read is paged, is the cursor of the request: the window it carries is taken out of it.
func (s *Service) orderedRange(q *RangeQuery, cursor *string) error {
	if err := s.resolveRange(q, cursor); err != nil {
		return err
	}
	return q.checkOrder()
}

// cappedRange is orderedRange for a read that also refuses a window of over 30 days.
func (s *Service) cappedRange(q *RangeQuery, cursor *string) error {
	if err := s.resolveRange(q, cursor); err != nil {
		return err
	}
	return q.checkWindow()
}

// offsetRange is cappedRange for a read paged by `offset`: it has no cursor to carry the window, so a later page must name it.
func (s *Service) offsetRange(q *RangeQuery, offset int) error {
	if offset > 0 && (q.From.IsZero() || q.To.IsZero()) {
		return validationAt("offset", "a later page needs `from` and `to`: pass the `window` of the first page")
	}
	return s.cappedRange(q, nil)
}

// resolveRange fills the bounds of q the caller left out, with the service clock or the window of the cursor.
func (s *Service) resolveRange(q *RangeQuery, cursor *string) error {
	var text string
	if cursor != nil {
		text = *cursor
	}
	out, inner, err := rangeOf(*q, text, s.now())
	if errors.Is(err, errWindowCursor) {
		return invalidCursor()
	}
	if err != nil {
		return err
	}
	*q = out
	if cursor != nil {
		*cursor = inner
	}
	return nil
}

// nextCursor is the cursor of the next page of a read over q: it carries the window when the API filled a bound.
func (q RangeQuery) nextCursor(next *string) *string {
	if next == nil || !q.defaulted {
		return next
	}
	return new(windowCursor(Range{From: q.From, To: q.To}, *next))
}

// wrapNeverCursor puts the window in the cursor of the page of a never retrieved figure.
func (q RangeQuery) wrapNeverCursor(out *NeverRetrieved) {
	if v := out.Result.Value; v != nil {
		v.Page.NextCursor = q.nextCursor(v.Page.NextCursor)
	}
}

func (q RangeQuery) window() Range { return Range{From: q.From, To: q.To, Defaulted: q.defaulted} }

// validationAt is a VALIDATION error of one field.
func validationAt(field, message string) error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}

// checkOrder refuses a range whose `from` is not before `to`.
func (q RangeQuery) checkOrder() error {
	if !q.From.Before(q.To) {
		return validationAt("from", "`from` must be before `to`")
	}
	return nil
}

// checkWindow refuses a window whose `from` is not before `to` or that is over 30 days.
func (q RangeQuery) checkWindow() error {
	if err := q.checkOrder(); err != nil {
		return err
	}
	if q.To.Sub(q.From) > maxWindow {
		return validationAt("to", "the window is at most 30 days")
	}
	return nil
}

// registerRead declares a read of an environment under a tag: public, project scope, the permission to read it.
func registerRead[I, O any](a *api.API, tag, id, path, summary, description string, mcp bool, h func(context.Context, guard.Tenant, *I) (*O, error)) {
	api.Register(a, readOperation(tag, id, path, summary, description, mcp), guard.Permission(readEnvironment), h)
}

// readOperation is the declaration of a read of an environment, for one that adds to it before it is registered.
func readOperation(tag, id, path, summary, description string, mcp bool) api.Operation {
	return api.Operation{
		ID: id, Method: http.MethodGet, Path: "/environments/{environmentId}/" + path, Tags: []string{tag},
		Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: mcp},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}
}

// Register declares the operations of the analytics module on a.
func Register(a *api.API, svc *Service) {
	registerDataViews(a, svc)
	registerSelections(a, svc)
	registerCapabilities(a, svc)
	registerMetrics(a, svc)
	registerOmissions(a, svc)
	registerHealth(a, svc)
	registerPipelines(a, svc)
	registerProvenance(a, svc)
	registerTurns(a, svc)
	registerChat(a, svc)
	registerAppCalls(a, svc)
	registerCatalog(a, svc)
	registerActions(a, svc)
}

type capabilitiesOutput struct{ Body EnvironmentCapabilitiesBody }

func registerCapabilities(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getEnvironmentCapabilities", Method: http.MethodGet, Path: "/environments/{environmentId}/capabilities",
		Tags: []string{environmentsTag}, Summary: "Signals of an environment",
		Description: "Which ones the core has seen, when, with what coverage, their state (`active`, `stopped`, `never_seen`, `not_collected`), " +
			"the integration that unlocks the ones that are not active, and what each one enables. Also the attributes the ingest left out in the " +
			"last 7 days, and the derived rows (calls, record reads and record writes).",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *EnvironmentPath) (*capabilitiesOutput, error) {
		out, err := svc.Capabilities(ctx, ctxOf(t), in.EnvironmentID)
		return &capabilitiesOutput{Body: capabilitiesBody(out)}, err
	})
}

func registerDataViews(a *api.API, svc *Service) {
	registerRead(a, dataTag, "getIndexHealth", "data/index-health", "Health of the index of an environment",
		"Declared-source coverage of the live chunks, ID stability, changes per day and the index lag (from the source change and from the pipeline read, measured apart), over `from` (inclusive) and `to` (exclusive). "+
			"A write belongs to the range by the end of its span and a parse by its start. The lag median and p95 interpolate linearly between the two nearest changes; ID stability compares two writes only when both carry the text hash of every chunk. "+
			"A figure whose signal is missing is `unavailable`, never 0. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *dataViewInput) (*indexHealthOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
				return nil, err
			}
			out, err := svc.IndexHealth(ctx, ctxOf(t), in.EnvironmentID, in.window())
			return &indexHealthOutput{Body: indexHealthBody(out)}, err
		})
	registerRead(a, dataTag, "getSourceFreshness", "data/sources", "Freshness of the sources of an environment",
		"Per source the last version, when it changed and whether the index has it; deleted sources that are still in the index first. Paginated with a cursor. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *sourcesInput) (*sourceFreshnessOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.SourceFreshness(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.page())
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &sourceFreshnessOutput{Body: sourceFreshnessBody(out)}, err
		})
	registerRead(a, dataTag, "getRecordsRead", "data/records", "Records the tools read, by data source",
		"By declared data source (`ctxflow.data.source`) with the distinct records of each and the ones written. The range is at most the 30 days before its end: "+
			"an open one is bounded. Without `from` and `to` the window is the last 24 hours. Paginated with a cursor. Ids and counts only, never the content of a row.", true,
		func(ctx context.Context, t guard.Tenant, in *sourcesInput) (*recordsReadOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.RecordsRead(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.page())
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &recordsReadOutput{Body: out}, err
		})
	registerRead(a, dataTag, "listRecordVersions", "data/record-versions", "The records of a window one by one",
		"Latest read, latest written version, writer and time. Without `from` and `to` the window is the last 24 hours; at most 30 days apart. `source` keeps one data source. "+
			"Ids and versions only, never the content of a row.", false,
		func(ctx context.Context, t guard.Tenant, in *recordVersionsInput) (*recordVersionsOutput, error) {
			if err := svc.cappedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			var source *string
			if in.Source != "" {
				source = &in.Source
			}
			out, err := svc.RecordVersions(ctx, ctxOf(t), in.EnvironmentID, in.window(), source, in.page())
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &recordVersionsOutput{Body: out}, err
		})
	registerRead(a, dataTag, "getDeliveredContext", "data/delivered", "Chunks given to the model in a range",
		"Total, per turn, the distribution of turns by chunks delivered and the documents delivered most. A chunk that a selection step left out, as the step declared it or as it is inferred from what the step kept, is not counted unless the turn got it again: the same rule as the delivered items of a turn. A chunk counts once per turn, with the document that any call of the turn declares for it, and a chunk with neither an id nor a text hash is not counted. Without retrieval ids the figure is `unavailable` with the reason and what unlocks it. "+
			"Ids and counts only, never content. The range uses the time each call was received. Without `from` and `to` the window is the last 24 hours.", false,
		func(ctx context.Context, t guard.Tenant, in *dataViewInput) (*deliveredOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
				return nil, err
			}
			out, err := svc.Delivered(ctx, ctxOf(t), in.EnvironmentID, in.window())
			return &deliveredOutput{Body: DeliveredBody{EnvironmentID: out.EnvironmentID, Range: out.Range, Result: figureBody(out.Result)}}, err
		})
	registerRead(a, dataTag, "getNeverRetrieved", "data/never-retrieved", "Live chunks that no agent retrieved in a range",
		"By document or by chunk (`level`), keyset-paged. Without retrieval ids or index writes, with no live chunk, or when the retrieved ids do not match the chunk ids of the index, "+
			"the figure is `unavailable` with the reason and what unlocks it. Ids, versions and counts only. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *neverRetrievedInput) (*neverRetrievedOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.NeverRetrieved(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.Level, in.page())
			in.wrapNeverCursor(&out)
			return &neverRetrievedOutput{Body: neverRetrievedBody(out)}, err
		})
}
