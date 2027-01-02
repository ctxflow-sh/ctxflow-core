// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package audit

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/export"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const eventsPath = "/organization/audit-events"

type listInput struct {
	From       time.Time `query:"from" doc:"Only changes at or after this time; by default 7 days before to."`
	To         time.Time `query:"to" doc:"Only changes before this time; by default now."`
	ActorID    string    `query:"actorId" minLength:"1" maxLength:"128" doc:"Only changes of this user or service key."`
	TargetType []string  `query:"targetType,explode" enum:"organization,member,invitation,project,environment,api_key,service_key,personal_token,alert_rule,alert_channel,llm_connection,model_price,score_field,evaluator,prompt,erasure" doc:"Only changes of these kinds of thing."`
	Action     string    `query:"action" minLength:"1" maxLength:"128" doc:"Only this action, such as member.role_updated."`
	ProjectID  string    `query:"projectId" minLength:"1" maxLength:"128" doc:"Only changes in this project."`
	Target     string    `query:"target" minLength:"1" maxLength:"256" doc:"The id of what changed, or a part of its name."`
	Cursor     string    `query:"cursor" minLength:"1" maxLength:"512" doc:"The nextCursor of the previous page, with the same filters."`
	Limit      int       `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Changes per page."`
}

type auditActor struct {
	Kind  string  `json:"kind" enum:"user,service_key,system"`
	ID    *string `json:"id" nullable:"true"`
	Label *string `json:"label" nullable:"true"`
}

// auditChange is a stored change on the wire: a side that is null is a field that was unset.
type auditChange struct {
	From api.AnyValue `json:"from,omitempty"`
	To   api.AnyValue `json:"to,omitempty"`
}

type auditEvent struct {
	ID              string                 `json:"id"`
	OccurredAt      string                 `json:"occurredAt" format:"date-time"`
	Actor           auditActor             `json:"actor"`
	Action          string                 `json:"action"`
	TargetType      string                 `json:"targetType"`
	TargetID        string                 `json:"targetId"`
	TargetLabel     *string                `json:"targetLabel" nullable:"true"`
	ProjectID       *string                `json:"projectId" nullable:"true"`
	ProjectName     *string                `json:"projectName" nullable:"true"`
	EnvironmentID   *string                `json:"environmentId" nullable:"true"`
	EnvironmentName *string                `json:"environmentName" nullable:"true"`
	Changes         map[string]auditChange `json:"changes"`
}

type auditEventPage struct {
	Items      []auditEvent `json:"items"`
	NextCursor *string      `json:"nextCursor" nullable:"true"`
}

func toEvent(e Entry) auditEvent {
	changes := make(map[string]auditChange, len(e.Changes))
	for field, c := range e.Changes {
		changes[field] = auditChange{From: api.AnyValue(c.From), To: api.AnyValue(c.To)}
	}
	return auditEvent{
		ID: e.ID, OccurredAt: wire.ISO(e.OccurredAt),
		Actor:  auditActor{Kind: e.ActorKind, ID: e.ActorID, Label: e.ActorLabel},
		Action: e.Action, TargetType: e.TargetType, TargetID: e.TargetID, TargetLabel: e.TargetLabel,
		ProjectID: e.ProjectID, ProjectName: e.ProjectName,
		EnvironmentID: e.EnvironmentID, EnvironmentName: e.EnvironmentName, Changes: changes,
	}
}

// RegisterRead declares the reads of the trail on a: the list and its CSV export, both paid.
func RegisterRead(a *api.API, gate license.Gate, r *Reader, log *slog.Logger) {
	permission := guard.Can("auditLog", "read")
	list := func(ctx context.Context, c guard.Tenant, in *listInput) (pagecursor.Page[Entry], error) {
		return r.List(ctx, c.TenantID, Filter{
			From: in.From, To: in.To, ActorID: in.ActorID, TargetTypes: in.TargetType, Action: in.Action,
			ProjectID: in.ProjectID, Target: in.Target,
		}, pagecursor.Request{Cursor: in.Cursor, Limit: in.Limit})
	}
	license.FeatureOperation(a, gate, license.FeatureAuditLog, api.Operation{
		ID: "listAuditEvents", Method: http.MethodGet, Path: eventsPath, Tags: []string{"Audit log"},
		Summary:     "Changes made in the organization and its projects",
		Description: "Newest first. Owner and admin.",
		Audience:    api.AudienceInternal, Status: api.StatusDone,
	}, permission, func(ctx context.Context, c guard.Tenant, in *listInput) (*struct{ Body auditEventPage }, error) {
		page, err := list(ctx, c, in)
		if err != nil {
			return nil, err
		}
		return &struct{ Body auditEventPage }{auditEventPage{Items: slicesx.Map(page.Items, toEvent), NextCursor: page.Next}}, nil
	})
	license.FeatureRoute(a, gate, license.FeatureAuditLog, http.MethodGet, api.Prefix+eventsPath+".csv", permission,
		func(w http.ResponseWriter, req *http.Request, c guard.Tenant) {
			exportCSV(a, r, log, w, req, c.TenantID)
		})
}

// exportCSV streams every entry that passes the filter of the request. The headers go out with the first batch, so a
// failing read still answers an error; a later failure breaks the download.
func exportCSV(a *api.API, r *Reader, log *slog.Logger, w http.ResponseWriter, req *http.Request, tenantID string) {
	now := r.now()
	f, err := parseFilter(req.URL.Query())
	if err == nil {
		f, err = f.window(time.Time{}, now)
	}
	if err != nil {
		a.WriteError(w, err)
		return
	}
	started := false
	err = r.Walk(req.Context(), tenantID, f, func(entries []Entry) error {
		var out strings.Builder
		if !started {
			started = true
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+exportFilename(f, now)+`"`)
			out.WriteString(strings.Join(csvColumns, ",") + "\r\n")
		}
		for _, e := range entries {
			cells, err := csvCells(e)
			if err != nil {
				return err
			}
			out.WriteString(export.CSVRecord(cells))
		}
		if _, err := w.Write([]byte(out.String())); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	})
	switch {
	case err == nil:
	case !started:
		a.WriteError(w, err)
	default:
		level := slog.LevelError
		if errors.Is(err, context.Canceled) {
			level = slog.LevelWarn // the client went away
		}
		log.Log(req.Context(), level, "audit: export failed", "tenantId", tenantID, "error", err.Error())
		panic(http.ErrAbortHandler)
	}
}
