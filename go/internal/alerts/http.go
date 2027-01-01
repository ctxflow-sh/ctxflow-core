package alerts

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ConditionFields is what a rule checks, as the create and preview bodies hold it.
type ConditionFields struct {
	EnvironmentID string            `json:"environmentId" minLength:"1" doc:"Environment of the project the rule watches."`
	Metric        string            `json:"metric" doc:"A metric of listAlertMetrics, such as turns.latency."`
	Stat          string            `json:"stat" doc:"A stat the metric has, such as p95."`
	Filter        map[string]string `json:"filter,omitempty" doc:"No filter is supported yet: leave it out or send {}."`
	Comparator    string            `json:"comparator" enum:">,>=,<,<=" doc:"How the value is compared with the threshold."`
	Threshold     float64           `json:"threshold" doc:"The value the metric is compared with, in the unit of the metric."`
	WindowSeconds int               `json:"windowSeconds" enum:"300,900,3600,21600,86400" doc:"Length of the window the value is computed over."`
	MinSamples    *int              `json:"minSamples,omitempty" minimum:"1" maximum:"1000000" doc:"Fewest units for avg, p95, p99, max and ratio; 10 when left out."`
}

func (f ConditionFields) spec() Spec {
	return Spec{
		Metric: f.Metric, Stat: f.Stat, Filter: f.Filter, Comparator: f.Comparator, Threshold: f.Threshold,
		WindowSeconds: f.WindowSeconds, MinSamples: f.MinSamples,
	}
}

// NewRuleBody is the body of the create route.
type NewRuleBody struct {
	ConditionFields
	Name        string   `json:"name" doc:"Name of the rule, unique in the environment, 1 to 120 characters after trimming."`
	Severity    string   `json:"severity" enum:"warning,critical" doc:"Severity of the notice."`
	RepeatEvery string   `json:"repeatEvery,omitempty" enum:"off,1h,4h,24h" doc:"How often the notice is written again while the rule fires; off when left out."`
	ChannelIDs  []string `json:"channelIds,omitempty" maxItems:"5" nullable:"false" doc:"Channels of the project the rule sends to, from listAlertChannels."`
}

// RulePatchBody is the body of the update route.
type RulePatchBody struct {
	Name          *string           `json:"name,omitempty" doc:"New name, 1 to 120 characters after trimming."`
	Metric        *string           `json:"metric,omitempty" doc:"New metric."`
	Stat          *string           `json:"stat,omitempty" doc:"New stat."`
	Filter        map[string]string `json:"filter,omitempty" doc:"No filter is supported yet."`
	Comparator    *string           `json:"comparator,omitempty" enum:">,>=,<,<=" doc:"New comparator."`
	Threshold     *float64          `json:"threshold,omitempty" doc:"New threshold."`
	WindowSeconds *int              `json:"windowSeconds,omitempty" enum:"300,900,3600,21600,86400" doc:"New window."`
	MinSamples    *int              `json:"minSamples,omitempty" minimum:"1" maximum:"1000000" doc:"New fewest units."`
	Severity      *string           `json:"severity,omitempty" enum:"warning,critical" doc:"New severity."`
	RepeatEvery   *string           `json:"repeatEvery,omitempty" enum:"off,1h,4h,24h" doc:"New repeat."`
	Enabled       *bool             `json:"enabled,omitempty" doc:"False stops the evaluation and closes the open episode."`
	Silence       *string           `json:"silence,omitempty" enum:"off,1h,8h,24h,7d,indefinite" doc:"Silences the notices for that long from now; off removes the silence."`
	ChannelIDs    []string          `json:"channelIds,omitempty" maxItems:"5" nullable:"false" doc:"New channels of the rule; [] removes them all."`
}

func (b RulePatchBody) patch() Patch {
	return Patch{
		Name: b.Name, Metric: b.Metric, Stat: b.Stat, Filter: b.Filter, Comparator: b.Comparator, Threshold: b.Threshold,
		WindowSeconds: b.WindowSeconds, MinSamples: b.MinSamples, Severity: b.Severity, RepeatEvery: b.RepeatEvery,
		Enabled: b.Enabled, Silence: b.Silence, ChannelIDs: b.ChannelIDs,
	}
}

// PreviewRequestBody is the body of the preview route.
type PreviewRequestBody struct {
	ConditionFields
	Range  string `json:"range,omitempty" enum:"6h,24h,7d" doc:"Also returns the series of the value over the last 6 hours, 24 hours or 7 days. Without it there is no series."`
	Period *int   `json:"period,omitempty" enum:"60,300,600,1800,3600,21600,86400" doc:"Length in seconds of each point of the series: shorter than the range, with at most 500 in it. Left out, the one nearest to the window. Ignored without a range."`
}

type (
	projectInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
	}
	listInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `query:"environmentId" doc:"Only the rules of this environment."`
	}
	createInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NewRuleBody
	}
	previewInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      PreviewRequestBody
	}
	rulePath struct {
		ProjectID string `path:"projectId" minLength:"1"`
		RuleID    string `path:"ruleId" minLength:"1" doc:"The rule: an id from listAlertRules."`
	}
	updateInput struct {
		ProjectID string `path:"projectId" minLength:"1"`
		RuleID    string `path:"ruleId" minLength:"1" doc:"The rule: an id from listAlertRules."`
		Body      RulePatchBody
	}
	episodesInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `query:"environmentId" doc:"Only the episodes of this environment."`
		RuleID        string `query:"ruleId" doc:"Only the episodes of this rule."`
		Cursor        string `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page, with the same filters."`
		Limit         int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Episodes per page."`
	}
)

const (
	metricsPath  = "/projects/{projectId}/alert-metrics"
	rulesPath    = "/projects/{projectId}/alert-rules"
	rulePathT    = rulesPath + "/{ruleId}"
	previewPath  = rulesPath + "/preview"
	episodesPath = "/projects/{projectId}/alert-episodes"
	resource     = "alertRule"
)

var operation = api.ProjectOperations("Alerts")

// read marks an operation that only reads as a tool of the MCP server.
func read(o api.Operation, tool string) api.Operation {
	o.MCP = &api.MCP{Expose: true, Description: tool}
	return o
}

// registerDeletion declares an operation that removes something with run, for an owner or admin, and answers with no
// body.
func registerDeletion[I any](a *api.API, o api.Operation, run func(ctx context.Context, c tenant.Context, in *I) error) {
	o.SuccessStatus, o.Destructive = http.StatusNoContent, true
	api.Register(a, o, guard.Can(resource, "configure"), api.NoContent(run))
}

// creation marks an operation that adds something.
func creation(o api.Operation) api.Operation {
	o.SuccessStatus = http.StatusCreated
	return o
}

// Register declares the operations of the alerts on a.
func Register(a *api.API, s *Service) {
	registerReads(a, s)
	registerEpisodes(a, s)
	registerChanges(a, s)
	registerChannels(a, s)
}

func registerReads(a *api.API, s *Service) {
	metrics := func(ctx context.Context, c tenant.Context, in *projectInput) ([]Metric, error) {
		return s.Metrics(ctx, c, in.ProjectID)
	}
	api.Register(a, read(operation("listAlertMetrics", http.MethodGet, metricsPath, "Metrics an alert rule can watch",
		"The catalogue, with the stats of each metric.", apierr.NotFound).
		Columns("id", "family", "unit", "stats", "usesMinSamples", "label"),
		"The metrics an alert rule can watch, with their stats and units."),
		guard.Can(resource, "read"), api.RespondList(metrics, toMetric))
	list := func(ctx context.Context, c tenant.Context, in *listInput) ([]Rule, error) {
		return s.List(ctx, c, in.ProjectID, in.EnvironmentID)
	}
	api.Register(a, read(operation("listAlertRules", http.MethodGet, rulesPath, "Alert rules of a project",
		"Oldest first, each with its state.", apierr.NotFound).
		Columns("id", "name", "environmentId", "metric", "stat", "comparator", "threshold", "windowSeconds", "state", "lastValue"),
		"The alert rules of a project with their state (firing, silenced, disabled, no_data, slow or ok)."),
		guard.Can(resource, "read"), api.RespondList(list, toRule))
	get := func(ctx context.Context, c tenant.Context, in *rulePath) (Rule, error) {
		return s.Get(ctx, c, in.ProjectID, in.RuleID)
	}
	api.Register(a, read(operation("getAlertRule", http.MethodGet, rulePathT, "One alert rule",
		"The rule with its state, last value and open episode.", apierr.NotFound),
		"One alert rule with its state, last value and open episode."),
		guard.Can(resource, "read"), api.Respond(get, toRule))
}

func registerEpisodes(a *api.API, s *Service) {
	list := func(ctx context.Context, c tenant.Context, in *episodesInput) (pagecursor.Page[Episode], error) {
		return s.Episodes(ctx, c, in.ProjectID, EpisodeFilter{EnvironmentID: in.EnvironmentID, RuleID: in.RuleID},
			pagecursor.Request{Cursor: in.Cursor, Limit: in.Limit})
	}
	api.Register(a, read(operation("listAlertEpisodes", http.MethodGet, episodesPath, "Alert episodes of a project",
		"The open ones first, then the newest, also those of deleted rules. Closed episodes are kept 90 days.", apierr.NotFound).
		Columns("id", "ruleName", "environmentId", "startedAt", "endedAt", "endReason", "worstValue", "silenced"),
		"The alert episodes of a project: what fired, when, and when it ended."),
		guard.Can(resource, "read"), api.Respond(list, func(p pagecursor.Page[Episode]) EpisodePageBody {
			return EpisodePageBody{Items: slicesx.Map(p.Items, toEpisode), NextCursor: p.Next}
		}))
}

func registerChanges(a *api.API, s *Service) {
	add := func(ctx context.Context, c tenant.Context, in *createInput) (Rule, error) {
		spec := in.Body.spec()
		spec.Name, spec.Severity, spec.RepeatEvery = in.Body.Name, in.Body.Severity, in.Body.RepeatEvery
		spec.ChannelIDs = in.Body.ChannelIDs
		return s.Create(ctx, c, in.ProjectID, in.Body.EnvironmentID, spec)
	}
	api.Register(a, operation("createAlertRule", http.MethodPost, rulesPath, "Add an alert rule",
		"409 `CONFLICT` when the name is in use in the environment, 409 `LIMIT_EXCEEDED` at `alert_rules.max`. Owner and admin.",
		apierr.NotFound, apierr.Conflict, apierr.LimitExceeded),
		guard.Can(resource, "configure"), api.Respond(add, toRule))
	change := func(ctx context.Context, c tenant.Context, in *updateInput) (Rule, error) {
		return s.Update(ctx, c, in.ProjectID, in.RuleID, in.Body.patch())
	}
	api.Register(a, operation("updateAlertRule", http.MethodPatch, rulePathT, "Change an alert rule",
		"Silencing needs a member; any other change an owner or admin. A new condition or disabling closes the open episode.",
		apierr.NotFound, apierr.Conflict),
		guard.Can(resource, "silence"), api.Respond(change, toRule))
	preview := func(ctx context.Context, c tenant.Context, in *previewInput) (Preview, error) {
		return s.Preview(ctx, c, in.ProjectID, in.Body.EnvironmentID, in.Body.spec(),
			SeriesRequest{Range: in.Body.Range, Period: in.Body.Period})
	}
	api.Register(a, operation("previewAlertRule", http.MethodPost, previewPath, "Current value of a condition",
		"The value of the window now and whether the rule would fire, and with `range` the value over time. Writes nothing.",
		apierr.NotFound),
		guard.Can(resource, "read"), api.Respond(preview, toPreview))
	remove := func(ctx context.Context, c tenant.Context, in *rulePath) error {
		return s.Delete(ctx, c, in.ProjectID, in.RuleID)
	}
	registerDeletion(a, operation("deleteAlertRule", http.MethodDelete, rulePathT, "Delete an alert rule",
		"Its open episode ends and nothing more is sent; its episodes stay in listAlertEpisodes. Owner and admin.", apierr.NotFound), remove)
}
