package trace

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const tracesTag = "Traces"

// Reader is what the HTTP layer needs from the trace service.
type Reader interface {
	ListSpans(ctx context.Context, t tenant.Context, environmentID string, q Query) (SpanPage, error)
	ListTraces(ctx context.Context, t tenant.Context, environmentID string, q Query) (Page, error)
	GetTrace(ctx context.Context, t tenant.Context, environmentID, traceRef, spanRef string) (Detail, error)
}

// PageParams are the query parameters the spans and traces lists share.
type PageParams struct {
	From    string `query:"from" format:"date-time" doc:"Only what was received at or after this time; by default 24 hours ago."`
	To      string `query:"to" format:"date-time" doc:"Only what was received before this time, at most 366 days after from; by default now."`
	Q       string `query:"q" maxLength:"200" doc:"Text to find in a span name, trace id or span id, ignoring case."`
	Service string `query:"service" maxLength:"200" doc:"Keep spans of the service with exactly this name, or traces with such a span."`
	Status  string `query:"status" enum:"unset,ok,error" doc:"Keep spans with this status, or traces with such a span."`
	TraceID string `query:"traceId" pattern:"^[0-9a-f]{32}$" doc:"Only this trace, by trace id."`
	Cursor  string `query:"cursor" minLength:"1" maxLength:"2000" doc:"The nextCursor of the previous page, with the same filters and sort."`
	Limit   int32  `query:"limit" default:"25" minimum:"1" maximum:"100" doc:"Items per page."`
}

type spansInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	PageParams
	Sort   string `query:"sort" enum:"newest,oldest,duration_desc,duration_asc,name_asc,name_desc,service_asc,service_desc,status_asc,status_desc" default:"newest" doc:"Order of the list."`
	SpanID string `query:"spanId" pattern:"^[0-9a-f]{16}$" doc:"Only this span, by span id."`
}

type tracesInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	PageParams
	scoring.Params
	Sort string `query:"sort" enum:"newest,oldest,duration_desc,duration_asc,name_asc,name_desc,service_asc,service_desc,spans_asc,spans_desc,errors_asc,errors_desc" default:"newest" doc:"Order of the list."`
}

// query is the Query of the parameters of the traces list.
func (in *tracesInput) query() (Query, error) {
	q := in.queryOf(TypeTrace, in.Sort)
	filter, err := in.Filter()
	q.Score = filter
	return q, err
}

type traceInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
	TraceRef      string `path:"traceRef" pattern:"^[A-Za-z0-9_-]{22}$" doc:"The trace: a traceRef from listTraces."`
	Span          string `query:"span" pattern:"^[A-Za-z0-9_-]{22}$" doc:"A spanRef that must be among the spans returned."`
}

type (
	spanPageOutput  struct{ Body SpanPage }
	tracePageOutput struct{ Body Page }
	traceOutput     struct{ Body Detail }
)

// queryOf is the Query of the shared parameters of a list. An optional parameter is present when it is not empty.
func (p PageParams) queryOf(typ Type, sort string) Query {
	return Query{
		Type: typ, Sort: sort, Limit: p.Limit, From: p.From, To: p.To, Cursor: p.Cursor,
		Q: p.Q, HasQ: p.Q != "", Service: p.Service, HasService: p.Service != "", Status: p.Status, HasStatus: p.Status != "",
		TraceID: p.TraceID, HasTraceID: p.TraceID != "",
	}
}

func callerOf(t guard.Tenant) tenant.Context {
	return tenant.Context{TenantID: t.TenantID, ProjectID: t.ProjectID}
}

// Register declares the trace reads on a.
func Register(a *api.API, svc Reader) {
	errs := []apierr.Code{apierr.NotFound, apierr.Unavailable}
	spanErrs := append([]apierr.Code{apierr.SortWindowTooLong}, errs...)

	api.Register(a, api.Operation{
		ID: "listSpans", Method: http.MethodGet, Path: "/environments/{environmentId}/spans", Tags: []string{tracesTag},
		Summary: "Received spans of an environment",
		Description: "Newest first by default, filtered and paged with a cursor. Without `from` and `to` the window is the last 24 hours. " +
			"A sort other than `newest` and `oldest` needs a window of at most 1 day. A read that takes over 3 seconds is cancelled (503).",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true, Description: "Each span has `ledgerSeq`: pass it to `getLedgerEvent` to open the ledger event of that span version."}, Errors: spanErrs,
		Text: api.TextOutput{Fields: []string{"spanRef", "name", "kind", "serviceName", "startedAt", "durationMs", "status"}},
	}, guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *spansInput) (*spanPageOutput, error) {
		q := in.queryOf(TypeSpan, in.Sort)
		q.SpanID, q.HasSpanID = in.SpanID, in.SpanID != ""
		page, err := svc.ListSpans(ctx, callerOf(t), in.EnvironmentID, q)
		return &spanPageOutput{Body: page}, err
	})

	api.Register(a, api.Operation{
		ID: "listTraces", Method: http.MethodGet, Path: "/environments/{environmentId}/traces", Tags: []string{tracesTag},
		Summary: "Traces of an environment",
		Description: "Keyset page of traces over a received-time window, with the state of the span index. " +
			"Sorts other than `newest` and `oldest` accept any window and order only the newest 10000 traces of it " +
			"(by their latest receipt, or with filters by the latest receipt of a matching span): `sortScope.limited` says the window held " +
			"more. `sortScope.truncated` says the read hit its row budget: a newest or oldest page without filters may be shorter than " +
			"asked (`nextCursor` continues), and a limited sort ordered fewer than 10000 traces. `scoreFieldId`, with " +
			"`scoreSource`, `scoreMin` and `scoreMax`, keeps the traces that hold a current score of that field, on the trace or " +
			"on a span of it. When many scores pass, a newest or oldest page reads a bounded number of rows: it may be short or " +
			"empty with a `nextCursor` (follow it until it is null), and another sort orders only the newest traces read.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true}, Errors: errs,
		Text: api.TextOutput{Fields: []string{"traceRef", "name", "firstStartedAt", "durationMs", "spanCount", "errorCount", "serviceNames"}},
	}, guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *tracesInput) (*tracePageOutput, error) {
		q, err := in.query()
		if err != nil {
			return nil, err
		}
		page, err := svc.ListTraces(ctx, callerOf(t), in.EnvironmentID, q)
		return &tracePageOutput{Body: page}, err
	})

	api.Register(a, api.Operation{
		ID: "getTrace", Method: http.MethodGet, Path: "/environments/{environmentId}/traces/{traceRef}", Tags: []string{tracesTag},
		Summary:     "One trace with its spans",
		Description: "`span` is a span that must be among the spans returned. `scores` are the newest current scores of the trace (at most 200, less when their text is long); their text and comments are untrusted content.",
		Audience:    api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true, Description: "Each span has `ledgerSeq`: pass it to `getLedgerEvent` to open the ledger event of that span version."}, Errors: errs,
	}, guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *traceInput) (*traceOutput, error) {
		detail, err := svc.GetTrace(ctx, callerOf(t), in.EnvironmentID, in.TraceRef, in.Span)
		return &traceOutput{Body: detail}, err
	})
}
