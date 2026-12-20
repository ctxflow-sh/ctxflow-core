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

// DefaultWindow is the window of a view with no `from` and no `to`: the last 24 hours (as the trace reads).
const DefaultWindow = 24 * time.Hour

// RangeQuery is the window of a view: `from` inclusive, `to` exclusive. A missing `to` is now and a missing `from` is
// `to` minus DefaultWindow; Resolve fills them before the handler runs.
type RangeQuery struct {
	From      time.Time `query:"from"`
	To        time.Time `query:"to"`
	defaulted bool
}

// Resolve fills the bounds the caller left out.
func (q *RangeQuery) Resolve(api.Context) []error {
	q.fillDefaults(time.Now())
	return nil
}

// fillDefaults sets a missing `to` to now and a missing `from` to `to` minus DefaultWindow.
func (q *RangeQuery) fillDefaults(now time.Time) {
	if q.To.IsZero() {
		q.To, q.defaulted = now.UTC().Truncate(time.Millisecond), true
	}
	if q.From.IsZero() {
		q.From, q.defaulted = q.To.Add(-DefaultWindow), true
	}
}

// PageQuery is the paging of a list: an opaque cursor from the previous page's `nextCursor`, and the page size.
type PageQuery struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
	Cursor string `query:"cursor" minLength:"1" maxLength:"200"`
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
	Level string `query:"level" enum:"documents,chunks" default:"documents"`
}

type recordVersionsInput struct {
	EnvironmentPath
	RangeQuery
	PageQuery
	Source string `query:"source" minLength:"1" maxLength:"4096"`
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
	api.Register(a, api.Operation{
		ID: id, Method: http.MethodGet, Path: "/environments/{environmentId}/" + path, Tags: []string{tag},
		Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: mcp},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), h)
}

// Register declares the operations of the analytics module on a.
func Register(a *api.API, svc *Service) {
	registerDataViews(a, svc)
	registerCapabilities(a, svc)
	registerMetrics(a, svc)
	registerOmissions(a, svc)
	registerHealth(a, svc)
	registerPipelines(a, svc)
	registerProvenance(a, svc)
	registerTurns(a, svc)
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
		"Declared-source coverage of the live chunks, ID stability, changes per day and lag from the source, over `from` (inclusive) and `to` (exclusive). "+
			"A figure whose signal is missing is `unavailable`, never 0. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *dataViewInput) (*indexHealthOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.IndexHealth(ctx, ctxOf(t), in.EnvironmentID, in.window())
			return &indexHealthOutput{Body: indexHealthBody(out)}, err
		})
	registerRead(a, dataTag, "getSourceFreshness", "data/sources", "Freshness of the sources of an environment",
		"Per source the last version, when it changed and whether the index has it; deleted sources that are still in the index first. Paginated with a cursor. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *sourcesInput) (*sourceFreshnessOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.SourceFreshness(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.page())
			return &sourceFreshnessOutput{Body: sourceFreshnessBody(out)}, err
		})
	registerRead(a, dataTag, "getRecordsRead", "data/records", "Records the tools read, by data source",
		"By declared data source (`ctxflow.data.source`) with the distinct records of each and the ones written. The range is at most the 30 days before its end: "+
			"an open one is bounded. Without `from` and `to` the window is the last 24 hours. Paginated with a cursor. Ids and counts only, never the content of a row.", true,
		func(ctx context.Context, t guard.Tenant, in *sourcesInput) (*recordsReadOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.RecordsRead(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.page())
			return &recordsReadOutput{Body: out}, err
		})
	registerRead(a, dataTag, "listRecordVersions", "data/record-versions", "The records of a window one by one",
		"Latest read, latest written version, writer and time. Without `from` and `to` the window is the last 24 hours; at most 30 days apart. `source` keeps one data source. "+
			"Ids and versions only, never the content of a row.", false,
		func(ctx context.Context, t guard.Tenant, in *recordVersionsInput) (*recordVersionsOutput, error) {
			if err := in.checkWindow(); err != nil {
				return nil, err
			}
			var source *string
			if in.Source != "" {
				source = &in.Source
			}
			out, err := svc.RecordVersions(ctx, ctxOf(t), in.EnvironmentID, in.window(), source, in.page())
			return &recordVersionsOutput{Body: out}, err
		})
	registerRead(a, dataTag, "getDeliveredContext", "data/delivered", "Chunks given to the model in a range",
		"Total, per turn, the distribution of turns by chunks delivered and the documents delivered most. Without retrieval ids the figure is `unavailable` with the reason and what unlocks it. "+
			"Ids and counts only, never content. Without `from` and `to` the window is the last 24 hours.", false,
		func(ctx context.Context, t guard.Tenant, in *dataViewInput) (*deliveredOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.Delivered(ctx, ctxOf(t), in.EnvironmentID, in.window())
			return &deliveredOutput{Body: DeliveredBody{EnvironmentID: out.EnvironmentID, Range: out.Range, Result: figureBody(out.Result)}}, err
		})
	registerRead(a, dataTag, "getNeverRetrieved", "data/never-retrieved", "Live chunks that no agent retrieved in a range",
		"By document or by chunk (`level`), keyset-paged. Without retrieval ids or index writes, with no live chunk, or when the retrieved ids do not match the chunk ids of the index, "+
			"the figure is `unavailable` with the reason and what unlocks it. Ids, versions and counts only. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *neverRetrievedInput) (*neverRetrievedOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.NeverRetrieved(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.Level, in.page())
			return &neverRetrievedOutput{Body: neverRetrievedBody(out)}, err
		})
}
