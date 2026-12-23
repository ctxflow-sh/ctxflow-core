// Package instance holds what the running deployment says about itself: health, the legal links and sign-in methods
// of the login screen, what the active organization may use (usage and entitlements), and the instance admin reads.
package instance

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

const (
	pingTimeout   = 5 * time.Second
	instanceTag   = "Instance"
	healthTag     = "Health"
	noticesPath   = "/third-party-notices.txt"
	noticesType   = "text/plain; charset=utf-8"
	maxNoticesLen = 16 << 20
)

// HealthBody is the 200 body of getHealth.
type HealthBody struct {
	Status  string `json:"status" enum:"ok"`
	DB      string `json:"db" enum:"ok"`
	Semconv string `json:"semconv"`
}

type healthOutput struct {
	Body HealthBody
}

// ingestBody is the report of the ingest check (ingestHealthSchema).
type ingestBody struct {
	// Status is off (check disabled), empty (nothing ingested yet), fresh or stale.
	Status string `json:"status" enum:"off,empty,fresh,stale"`
	Stale  bool   `json:"stale"`
	// AgeSeconds is the seconds since the newest ingested event of the deployment; null when there is none.
	AgeSeconds *int64 `json:"ageSeconds" nullable:"true" minimum:"0"`
	// StaleAfterHours is the configured threshold in hours; null when the check is off.
	StaleAfterHours *float64 `json:"staleAfterHours" nullable:"true" exclusiveMinimum:"0"`
}

type ingestOutput struct{ Body ingestBody }

// legalBody is a LegalLinks object or null.
type legalOutput struct {
	Body api.Nullable[legalBody]
}

type legalBody struct {
	TermsURL     string `json:"termsUrl"`
	PrivacyURL   string `json:"privacyUrl"`
	TermsVersion string `json:"termsVersion"`
}

type rebuildOutput struct {
	Body struct {
		Pending int  `json:"pending" minimum:"0"`
		Capped  bool `json:"capped"`
	}
}

type demoAgentOutput struct {
	Body struct {
		Enabled bool `json:"enabled"`
		Chat    bool `json:"chat"`
	}
}

type exportsBody struct {
	Used     int64  `json:"used" minimum:"0"`
	Limit    *int64 `json:"limit" nullable:"true" exclusiveMinimum:"0"`
	ResetsAt string `json:"resetsAt" format:"date-time"`
}

type usageBody struct {
	// Month is the month of the counter, YYYY-MM (UTC).
	Month string `json:"month" pattern:"^\\d{4}-\\d{2}$"`
	Spans int64  `json:"spans" minimum:"0"`
	// Quota is spans.per_month; null when unset.
	Quota *int64 `json:"quota" nullable:"true" exclusiveMinimum:"0"`
	// HardCap is spans.per_month times spans.hard_cap_factor; null when either is unset or the organization is metered.
	HardCap *int64 `json:"hardCap" nullable:"true" exclusiveMinimum:"0" doc:"Spans per month at or over which ingest answers 429 (spans.per_month times spans.hard_cap_factor, rounded up); null when either is unset, and always null when metered: a metered organization has no hard cap."`
	// Metered is true when the organization has the spans_metered feature: usage over the quota is billed and no hard cap applies.
	Metered bool `json:"metered" doc:"True when the organization is on a metered plan: usage over the quota is billed, ingest is never refused for volume and hardCap and warnAt are null."`
	// WarnAt is the spans at which the early warning of the quota starts (spans.per_month times spans.warn_percent over 100, rounded up); null when there is no quota, the organization is metered or the warning is off.
	WarnAt *int64 `json:"warnAt" nullable:"true" exclusiveMinimum:"0" doc:"Spans at which the early warning of the quota starts (quota times spans.warn_percent over 100, rounded up); null when there is no quota, the organization is metered or the warning is off."`
	// ResetsAt is the start of the next UTC month: when the counter resets.
	ResetsAt string      `json:"resetsAt" format:"date-time"`
	Exports  exportsBody `json:"exports"`
}

type usageOutput struct{ Body usageBody }

type featureBody struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type entitlementLicenseBody struct {
	// Scope is instance when the instance cert covers every org, org for the cert of this org.
	Scope string `json:"scope" enum:"instance,org"`
	Plan  string `json:"plan"`
	// State is active, grace or expired (an expired cert gives no features: the plan is free).
	State  string `json:"state" enum:"active,grace,expired"`
	Exp    int64  `json:"exp"`
	SubEnd int64  `json:"subEnd"`
}

type entitlementsBody struct {
	Plan     string        `json:"plan"`
	Features []featureBody `json:"features" nullable:"false"`
	// Limits are the named limits that have a value; one that is absent has no limit.
	Limits map[string]float64 `json:"limits"`
	// License is the cert the plan comes from (or the last org cert, when it expired); null when there is none.
	License api.Nullable[entitlementLicenseBody] `json:"license"`
	// LicenseSource says whether a license source is configured (a license key or server URL in the environment, or a
	// cert of the instance or of this organization): the UI shows the license page and the plan only then.
	LicenseSource bool    `json:"licenseSource"`
	PurchaseURL   *string `json:"purchaseUrl" nullable:"true" doc:"Quick purchase page of the license server for the active organization. Only the owner of the organization gets it: null for anyone else, before the instance has an id, and when the public URL of the instance (CTXFLOW_BASE_URL) is not https."`
	AccountURL    *string `json:"accountUrl" nullable:"true" doc:"Account page of the license server, where the buyer manages licenses. Only the owner of the active organization gets it: null for anyone else."`
}

type entitlementsOutput struct{ Body entitlementsBody }

// Register declares the operations of the instance module on a.
func Register(a *api.API, svc *Service) {
	registerHealth(a, svc)
	registerLoginScreen(a, svc)
	registerOrganization(a, svc)
	registerNotices(a, svc.cfg.NoticesFile)
}

func registerHealth(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID:      "getHealth",
		Method:  http.MethodGet,
		Path:    "/health",
		Tags:    []string{healthTag},
		Summary: "Liveness and database reachability",
		Description: "200 while the process and the database answer; 503 with the health report when the database is unreachable. " +
			"Use it for the container healthcheck.",
		Audience: api.AudiencePublic,
		Status:   api.StatusDone,
		Scope:    api.ScopeInstance,
		MCP:      &api.MCP{Expose: false},
		Errors:   []apierr.Code{apierr.Degraded},
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, _ *struct{}) (*healthOutput, error) {
		ctx, cancel := context.WithTimeout(ctx, pingTimeout)
		defer cancel()
		if err := svc.repo.Ping(ctx); err != nil {
			return nil, apierr.Of(apierr.Degraded, "", apierr.DegradedData{Status: "degraded", DB: "unreachable", Semconv: semconv.Version})
		}
		return &healthOutput{Body: HealthBody{Status: "ok", DB: "ok", Semconv: semconv.Version}}, nil
	})

	api.Register(a, api.Operation{
		ID:      "getIngestHealth",
		Method:  http.MethodGet,
		Path:    "/health/ingest",
		Tags:    []string{healthTag},
		Summary: "Ingest staleness for an uptime monitor",
		Description: "With `CTXFLOW_INGEST_STALE_HOURS` unset the check is off and the answer is 200 `off`. Otherwise 200 while the newest ingested " +
			"event is newer than the threshold (or nothing was ingested yet), 503 when it is older or the database cannot be read.",
		Audience: api.AudiencePublic,
		Status:   api.StatusDone,
		Scope:    api.ScopeInstance,
		MCP:      &api.MCP{Expose: false},
		Errors:   []apierr.Code{apierr.IngestStale, apierr.Unavailable},
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, _ *struct{}) (*ingestOutput, error) {
		health, err := svc.IngestHealth(ctx)
		if err != nil {
			svc.log.Error("health: ingest check failed", "route", api.Prefix+"/health/ingest", "error", err.Error())
			return nil, apierr.New(apierr.Unavailable, "")
		}
		body := ingestBody(health)
		if health.Stale {
			return nil, apierr.Of(apierr.IngestStale, "", apierr.IngestHealthData{
				Status: body.Status, Stale: body.Stale, AgeSeconds: body.AgeSeconds, StaleAfterHours: body.StaleAfterHours,
			})
		}
		return &ingestOutput{Body: body}, nil
	})
}

func registerLoginScreen(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getLegalLinks", Method: http.MethodGet, Path: "/legal", Tags: []string{instanceTag},
		Summary:     "Terms and privacy links",
		Description: "`null` when no terms acceptance is required.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, guard.None(), func(context.Context, guard.Anonymous, *struct{}) (*legalOutput, error) {
		links := svc.cfg.Legal
		if links == nil {
			return &legalOutput{}, nil
		}
		return &legalOutput{Body: api.Some(legalBody{TermsURL: links.TermsURL, PrivacyURL: links.PrivacyURL, TermsVersion: links.TermsVersion})}, nil
	})

	api.Register(a, api.Operation{
		ID: "getRebuildStatus", Method: http.MethodGet, Path: "/rebuild", Tags: []string{instanceTag},
		Summary: "Chains still waiting to be rebuilt after an upgrade",
		Description: "Instance admins only. `pending` counts the chains whose projection is older than the running version, up to a cap; `capped` " +
			"is true when more wait. Zero when nothing is being rebuilt.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, _ *struct{}) (*rebuildOutput, error) {
		pending, capped, err := svc.PendingRebuild(ctx)
		if err != nil {
			return nil, err
		}
		out := &rebuildOutput{}
		out.Body.Pending, out.Body.Capped = pending, capped
		return out, nil
	})

	api.Register(a, api.Operation{
		ID: "getDemoAgentStatus", Method: http.MethodGet, Path: "/demo-agent", Tags: []string{instanceTag},
		Summary: "Whether the demo agent is on and can chat",
		Description: "`enabled` when the instance is configured with a demo agent service; `chat` when that service answers and has its " +
			"AI keys.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.None(), func(ctx context.Context, _ guard.Anonymous, _ *struct{}) (*demoAgentOutput, error) {
		out := &demoAgentOutput{}
		out.Body.Enabled, out.Body.Chat = svc.DemoAgentStatus(ctx)
		return out, nil
	})
}

func registerOrganization(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getUsage", Method: http.MethodGet, Path: "/usage", Tags: []string{"Usage"},
		Summary:     "Span usage of the active organization this month",
		Description: "Counted against its effective limits (license first, then configuration). Any member may read it. `metered` is true on a metered plan: usage over the quota is billed, ingest is never refused for volume, and `hardCap` and `warnAt` are null. Otherwise `hardCap` is the spans at which ingest answers 429 (null for no cap) and `warnAt` is the spans at which the early warning of the quota starts (null for no warning).",
		Audience:    api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeOrganization, MCP: &api.MCP{Expose: true},
	}, guard.Can("project", "read"),
		func(ctx context.Context, t guard.Tenant, _ *struct{}) (*usageOutput, error) {
			u, err := svc.Usage(ctx, t.TenantID)
			if err != nil {
				return nil, err
			}
			return &usageOutput{Body: usageBody{
				Month: u.Month, Spans: u.Spans, Quota: u.Quota, HardCap: u.HardCap, Metered: u.Metered, WarnAt: u.WarnAt, ResetsAt: wire.ISO(u.ResetsAt),
				Exports: exportsBody{Used: u.Exports.Used, Limit: u.Exports.Limit, ResetsAt: wire.ISO(u.Exports.ResetsAt)},
			}}, nil
		})

	api.Register(a, api.Operation{
		ID: "getEntitlements", Method: http.MethodGet, Path: "/entitlements", Tags: []string{"Entitlements"},
		Summary: "What the active organization may use",
		Description: "Plan, the paid features that are on, the limits and the cert they come from. A limit that is absent has no limit. " +
			"The owner of the organization also gets `purchaseUrl`, the account page of the license server.",
		Audience: api.AudienceInternal, Status: api.StatusDone,
	}, guard.OptionalTenant(), func(ctx context.Context, s guard.SessionTenant, _ *struct{}) (*entitlementsOutput, error) {
		ent, err := svc.ent.Entitlements(ctx, s.TenantID)
		if err != nil {
			return nil, err
		}
		source, err := svc.ent.SourceConfigured(ctx, ent.License != nil)
		if err != nil {
			return nil, err
		}
		body := entitlementsBodyOf(ent, source)
		if s.TenantID != "" && s.Role == string(auth.RoleOwner) {
			status, err := svc.ent.LicenseStatus(ctx)
			if err != nil {
				return nil, err
			}
			body.PurchaseURL = svc.ent.OrgBuyURL(status.InstanceID, s.TenantID)
			body.AccountURL = svc.ent.AccountURL()
		}
		return &entitlementsOutput{Body: body}, nil
	})
}

func entitlementsBodyOf(ent license.Entitlements, source bool) entitlementsBody {
	labels := map[string]string{}
	for _, f := range license.ActiveFeatures() {
		labels[f.Name] = f.Label
	}
	features := make([]featureBody, 0, len(ent.Features))
	for _, name := range ent.Features {
		label, ok := labels[name]
		if !ok {
			label = name
		}
		features = append(features, featureBody{Name: name, Label: label})
	}
	body := entitlementsBody{Plan: ent.Plan, Features: features, Limits: ent.Limits, LicenseSource: source}
	if body.Limits == nil {
		body.Limits = map[string]float64{}
	}
	if l := ent.License; l != nil {
		body.License = api.Some(entitlementLicenseBody{Scope: string(l.Scope), Plan: l.Plan, State: string(l.State), Exp: l.Exp, SubEnd: l.SubEnd})
	}
	return body
}

// registerNotices serves the third-party notices file as text (GET and HEAD); 404 where the file does not exist.
func registerNotices(a *api.API, file string) {
	api.Raw(a, http.MethodGet, noticesPath, guard.None(), func(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
		text, err := os.ReadFile(filepath.Clean(file))
		if err != nil || len(text) > maxNoticesLen {
			a.WriteError(w, apierr.NewNotFound("Not Found"))
			return
		}
		w.Header().Set("Content-Type", noticesType)
		_, _ = w.Write(text) // the client is gone when this fails; nothing to do
	})
}
