package environments

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
)

// EnvironmentBody is an environment as the create and rename routes return it: the stored row, times in ISO 8601.
type EnvironmentBody struct {
	ID        string `json:"id"`
	TenantID  string `json:"tenantId"`
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	CreatedAt string `json:"createdAt" format:"date-time"`
	// IgnoredAttributes are the attributes the ingest left out, per day; {} before the first write.
	IgnoredAttributes   map[string]any `json:"ignoredAttributes"`
	DeletedAt           *string        `json:"deletedAt" format:"date-time" nullable:"true"`
	LedgerRetentionDays *int32         `json:"ledgerRetentionDays" nullable:"true"`
}

// toEnvironmentBody maps a stored environment to its wire form. A stored value of another shape than the ingest writes
// reads as empty, like the ingest does.
func toEnvironmentBody(e Environment) EnvironmentBody {
	return EnvironmentBody{
		ID: e.ID, TenantID: e.TenantID, ProjectID: e.ProjectID, Name: e.Name, Slug: e.Slug, CreatedAt: wire.ISO(e.CreatedAt),
		IgnoredAttributes: ignoredAttributes(e.IgnoredAttributes), DeletedAt: wire.ISOPtr(e.DeletedAt),
		LedgerRetentionDays: e.LedgerRetentionDays,
	}
}

// ignoredAttributes reads the stored value: the buckets the ingest wrote, or {} when it has not written yet or the
// value is not of that shape.
func ignoredAttributes(stored []byte) map[string]any {
	var v map[string]any
	if json.Unmarshal(stored, &v) != nil {
		return map[string]any{}
	}
	_, written := v["writtenAt"].(string)
	_, days := v["days"].(map[string]any)
	if !written || !days {
		return map[string]any{}
	}
	return v
}

// SideBody is one side of the ingest: its state and the newest event of its signals.
type SideBody struct {
	State       string  `json:"state" enum:"waiting,silent,receiving"`
	LastEventAt *string `json:"lastEventAt" format:"date-time" nullable:"true"`
}

// RejectionBody is the newest pending rejection of a key and the key it hit.
type RejectionBody struct {
	At      string `json:"at" format:"date-time"`
	Reason  string `json:"reason" enum:"revoked,wrong_secret"`
	KeyID   string `json:"keyId"`
	KeyName string `json:"keyName"`
}

// StoppedBody is an agent-side signal that stopped while turns keep arriving.
type StoppedBody struct {
	Signal  string `json:"signal" enum:"agent-turns,identity,tools,retrieval-ids,item-metadata,item-hash,usage,ingestion,index-writes,source-reads,target-system"`
	Name    string `json:"name"`
	DaysAgo int    `json:"daysAgo"`
}

// StatusBody is the ingest status of an environment.
type StatusBody struct {
	EnvironmentID string `json:"environmentId"`
	// Kind: Development is quiet by design, so its silence is not a warning.
	Kind string `json:"kind" enum:"development,staging,production,other"`
	// State is the overall state: rejected and no_key come from the keys and cover both sides, else the agent's.
	State string `json:"state" enum:"rejected,waiting,no_key,silent,receiving"`
	// Agent is the agent's traces. It is never silent before its first trace.
	Agent SideBody `json:"agent"`
	// Ingestion is the instrumented ingestion; null when it never sent anything.
	Ingestion api.Nullable[SideBody] `json:"ingestion"`
	// LastEventAt is the same as agent.lastEventAt.
	LastEventAt *string `json:"lastEventAt" format:"date-time" nullable:"true"`
	// Rejection is set only in the state rejected: the newest pending 401. Null for callers without apiKey:read.
	Rejection api.Nullable[RejectionBody] `json:"rejection"`
	// Stopped are the agent-side signals in state stopped while turns keep arriving.
	Stopped []StoppedBody `json:"stopped"`
	// ActiveKeys are the keys that are not revoked.
	ActiveKeys int `json:"activeKeys"`
}

// RowBody is a row of the environment list.
type RowBody struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"projectId"`
	Name      string     `json:"name"`
	Slug      string     `json:"slug"`
	CreatedAt string     `json:"createdAt" format:"date-time"`
	Status    StatusBody `json:"status"`
}

func sideBody(s side) SideBody {
	return SideBody{State: s.state, LastEventAt: wire.ISOPtr(s.lastEventAt)}
}

func toRowBody(r StatusRow) RowBody {
	st := r.status
	body := StatusBody{
		EnvironmentID: r.ID, Kind: st.kind, State: st.state, Agent: sideBody(st.agent), LastEventAt: wire.ISOPtr(st.agent.lastEventAt),
		Stopped: make([]StoppedBody, len(st.stopped)), ActiveKeys: st.activeKeys,
	}
	if st.ingestion != nil {
		i := sideBody(*st.ingestion)
		body.Ingestion = api.Some(i)
	}
	if rj := st.rejection; rj != nil {
		body.Rejection = api.Some(RejectionBody{At: wire.ISO(rj.at), Reason: rj.reason, KeyID: rj.keyID, KeyName: rj.keyName})
	}
	for i, s := range st.stopped {
		body.Stopped[i] = StoppedBody{Signal: s.signal, Name: s.name, DaysAgo: s.daysAgo}
	}
	return RowBody{ID: r.ID, ProjectID: r.ProjectID, Name: r.Name, Slug: r.Slug, CreatedAt: wire.ISO(r.CreatedAt), Status: body}
}

// SettingsBody is the settings of an environment: the days its ledger is kept, or null for forever.
type SettingsBody struct {
	LedgerRetentionDays *int32 `json:"ledgerRetentionDays" nullable:"true"`
}

// SettingsPatchBody is the body of the settings route.
type SettingsPatchBody struct {
	LedgerRetentionDays *int `json:"ledgerRetentionDays" required:"true" nullable:"true" minimum:"1" maximum:"3650" doc:"Days the ledger is kept; null keeps it forever."`
}

// NameBody is the body of the create and rename routes.
type NameBody struct {
	Name string `json:"name" doc:"Name of the environment, 1 to 40 characters after trimming."`
}

type projectPath struct {
	ProjectID string `path:"projectId" minLength:"1"`
}

type environmentPath struct {
	ProjectID     string `path:"projectId" minLength:"1"`
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type (
	statusInput struct {
		EnvironmentID string `path:"environmentId" minLength:"1"`
	}
	statusOutput      struct{ Body StatusBody }
	listOutput        struct{ Body []RowBody }
	environmentOutput struct{ Body EnvironmentBody }
	createInput       struct {
		ProjectID string `path:"projectId" minLength:"1"`
		Body      NameBody
	}
	renameInput struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		Body          NameBody
	}
	settingsOutput struct{ Body SettingsBody }
	settingsInput  struct {
		ProjectID     string `path:"projectId" minLength:"1"`
		EnvironmentID string `path:"environmentId" minLength:"1"`
		Body          SettingsPatchBody
	}
)

const (
	base = "/projects/{projectId}/environments"
	one  = base + "/{environmentId}"
)

// public is the declaration of a public operation of project scope that the MCP server does not expose.
func public(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Environments"}, Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Errors: errs,
	}
}

// internal is the declaration of an operation that is not part of the public API.
func internal(id, method, path, summary, description string, errs ...apierr.Code) api.Operation {
	return api.Operation{
		ID: id, Method: method, Path: path, Tags: []string{"Environments"}, Summary: summary, Description: description,
		Audience: api.AudienceInternal, Status: api.StatusDone, Errors: errs,
	}
}

// Register declares the operations of the environments module on a.
func Register(a *api.API, s *Service) {
	registerCrud(a, s)
	registerSettings(a, s)
	registerLifecycle(a, s)
}

func registerCrud(a *api.API, s *Service) {
	statusOp := public("getEnvironmentStatus", http.MethodGet, "/environments/{environmentId}/status", "Ingest status of an environment",
		"The agent and the ingestion apart, or rejected / no key from the keys. Another organization's environment is a 404.", apierr.NotFound)
	api.Register(a, statusOp, guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *statusInput) (*statusOutput, error) {
		row, err := s.Status(ctx, tenant.From(t), in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		return &statusOutput{Body: toRowBody(row).Status}, nil
	})
	list := public("listEnvironments", http.MethodGet, base, "Environments of a project with their ingest status", "", apierr.NotFound).
		Columns("id", "name", "slug", "status.state", "status.lastEventAt", "status.activeKeys")
	list.MCP = &api.MCP{Expose: true, Description: "Takes a project id from listProjects. Returns the environment ids that every environment read needs."}
	api.Register(a, list, guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *projectPath) (*listOutput, error) {
		rows, err := s.List(ctx, tenant.From(t), in.ProjectID)
		if err != nil {
			return nil, err
		}
		out := make([]RowBody, len(rows))
		for i, r := range rows {
			out[i] = toRowBody(r)
		}
		return &listOutput{Body: out}, nil
	})
	api.Register(a, public("createEnvironment", http.MethodPost, base, "Creates an environment",
		"The ledger retention starts at the default, capped by the plan limit. 409 when the name (slug) is in use.",
		apierr.NotFound, apierr.Conflict),
		guard.Can("environment", "create"), func(ctx context.Context, t guard.Tenant, in *createInput) (*environmentOutput, error) {
			e, err := s.Create(ctx, tenant.From(t), in.ProjectID, in.Body.Name)
			if err != nil {
				return nil, err
			}
			return &environmentOutput{Body: toEnvironmentBody(e)}, nil
		})
	api.Register(a, public("renameEnvironment", http.MethodPatch, one, "Renames an environment",
		"The slug is its stable identifier and does not change.", apierr.NotFound),
		guard.Can("environment", "update"), func(ctx context.Context, t guard.Tenant, in *renameInput) (*environmentOutput, error) {
			e, err := s.Rename(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Body.Name)
			if err != nil {
				return nil, err
			}
			return &environmentOutput{Body: toEnvironmentBody(e)}, nil
		})
}

func registerSettings(a *api.API, s *Service) {
	api.Register(a, public("getEnvironmentSettings", http.MethodGet, one+"/settings", "Settings of an environment",
		"The days its ledger is kept, or null for forever.", apierr.NotFound),
		guard.Can("environment", "read"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*settingsOutput, error) {
			days, err := s.Settings(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			return &settingsOutput{Body: SettingsBody{LedgerRetentionDays: days}}, nil
		})
	api.Register(a, public("updateEnvironmentSettings", http.MethodPatch, one+"/settings", "Changes the settings of an environment",
		"A value above `retention.max_days` (and \"forever\", when that limit is set) is refused with `LIMIT_EXCEEDED`; "+
			"a retention already stored above a lowered limit stays until it is changed.", apierr.NotFound, apierr.LimitExceeded).AsDestructive(),
		guard.Can("environment", "update"), func(ctx context.Context, t guard.Tenant, in *settingsInput) (*settingsOutput, error) {
			days, err := s.UpdateSettings(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID, in.Body.LedgerRetentionDays)
			if err != nil {
				return nil, err
			}
			return &settingsOutput{Body: SettingsBody{LedgerRetentionDays: days}}, nil
		})
}

func registerLifecycle(a *api.API, s *Service) {
	api.Register(a, internal("deleteEnvironment", http.MethodDelete, one, "Deletes an environment",
		"It disappears at once and its API keys stop working; its data is purged after the grace period.", apierr.NotFound),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*purge.DeleteOutput, error) {
			m, err := s.Delete(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			return &purge.DeleteOutput{Body: purge.ToDeleteResult(m)}, nil
		})
	api.Register(a, internal("getEnvironmentDeleteImpact", http.MethodGet, one+"/delete-impact", "What deleting the environment removes", "",
		apierr.NotFound),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*purge.ImpactOutput, error) {
			i, err := s.DeleteImpact(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			return &purge.ImpactOutput{Body: purge.ToDeleteImpact(i)}, nil
		})
	api.Register(a, internal("getEnvironmentPendingImpact", http.MethodGet, one+"/pending-impact",
		"What \"Delete now\" removes for an environment pending deletion", "", apierr.NotFound),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*purge.ImpactOutput, error) {
			i, err := s.PendingImpact(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID)
			if err != nil {
				return nil, err
			}
			return &purge.ImpactOutput{Body: purge.ToDeleteImpact(i)}, nil
		})
	api.Register(a, internal("purgeEnvironment", http.MethodPost, one+"/purge", "Deletes a pending environment now",
		"Marks it to be purged without waiting for the grace period. It cannot be undone. 404 when it is not marked deleted; "+
			"409 when its project is deleted too.", apierr.NotFound, apierr.Conflict),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*purge.NowOutput, error) {
			if err := s.PurgeNow(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID); err != nil {
				return nil, err
			}
			return &purge.NowOutput{Body: purge.NowResultBody{Purging: true}}, nil
		})
	api.Register(a, internal("restoreEnvironment", http.MethodPost, one+"/restore", "Undoes the delete of an environment inside its grace period",
		"It and the API keys that the delete revoked come back. 404 when it is not marked deleted; 409 when its project is deleted "+
			"or once its purge has started.", apierr.NotFound, apierr.Conflict),
		guard.Can("environment", "delete"), func(ctx context.Context, t guard.Tenant, in *environmentPath) (*purge.RestoreOutput, error) {
			if err := s.Restore(ctx, tenant.From(t), in.ProjectID, in.EnvironmentID); err != nil {
				return nil, err
			}
			return &purge.RestoreOutput{Body: purge.RestoreResultBody{Restored: true}}, nil
		})
}
