// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-jet/jet/v2/postgres"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db/jet/ctxflow/public/table"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// position is where a page starts: after the entry of At and ID, in the window that starts at From.
type position struct {
	From time.Time `json:"f"`
	At   time.Time `json:"t"`
	ID   string    `json:"i"`
}

type eventRow struct {
	ID            string    `db:"id"`
	OccurredAt    time.Time `db:"occurred_at"`
	ActorKind     string    `db:"actor_kind"`
	ActorID       *string   `db:"actor_id"`
	ActorLabel    string    `db:"actor_label"`
	Action        string    `db:"action"`
	TargetType    string    `db:"target_type"`
	TargetID      string    `db:"target_id"`
	TargetLabel   *string   `db:"target_label"`
	ProjectID     *string   `db:"project_id"`
	EnvironmentID *string   `db:"environment_id"`
	Changes       []byte    `db:"changes"`
}

// condition is the rows of the organization in the window of f that pass its filters and follow after.
func condition(tenantID string, f Filter, after position) postgres.BoolExpression {
	e := table.AuditEvent
	where := e.TenantID.EQ(postgres.String(tenantID)).AND(e.OccurredAt.GT_EQ(postgres.TimestampzT(f.From)))
	if !f.To.IsZero() {
		where = where.AND(e.OccurredAt.LT(postgres.TimestampzT(f.To)))
	}
	if after.ID != "" {
		at := postgres.TimestampzT(after.At)
		// The first term bounds the index scan; the second drops the entries of the same instant already given.
		where = where.AND(e.OccurredAt.LT_EQ(at)).AND(e.OccurredAt.LT(at).OR(e.ID.LT(postgres.String(after.ID))))
	}
	if f.ActorID != "" {
		where = where.AND(e.ActorID.EQ(postgres.String(f.ActorID)))
	}
	if len(f.TargetTypes) > 0 {
		where = where.AND(e.TargetType.IN(slicesx.Map(f.TargetTypes, func(t string) postgres.Expression {
			return postgres.String(t)
		})...))
	}
	if f.Action != "" {
		where = where.AND(e.Action.EQ(postgres.String(f.Action)))
	}
	if f.ProjectID != "" {
		where = where.AND(e.ProjectID.EQ(postgres.String(f.ProjectID)))
	}
	if f.Target != "" {
		label := postgres.LOWER(e.TargetLabel).LIKE(postgres.LOWER(postgres.String(likePattern(f.Target))))
		where = where.AND(e.TargetID.EQ(postgres.String(f.Target)).OR(label))
	}
	return where
}

// readEntries is up to limit entries after a position, newest first, with the current names of their projects and
// environments, which are read only for the rows kept.
func readEntries(ctx context.Context, tx db.TenantTx, f Filter, after position, limit int) ([]Entry, error) {
	e := table.AuditEvent
	stmt := postgres.SELECT(
		e.ID.AS("id"), e.OccurredAt.AS("occurred_at"), e.ActorKind.AS("actor_kind"), e.ActorID.AS("actor_id"),
		e.ActorLabel.AS("actor_label"), e.Action.AS("action"), e.TargetType.AS("target_type"),
		e.TargetID.AS("target_id"), e.TargetLabel.AS("target_label"), e.ProjectID.AS("project_id"),
		e.EnvironmentID.AS("environment_id"), e.Changes.AS("changes"),
	).FROM(e).WHERE(condition(tx.TenantID(), f, after)).
		ORDER_BY(e.OccurredAt.DESC(), e.ID.DESC()).LIMIT(int64(limit))
	rows, err := db.Collect[eventRow](ctx, tx, stmt)
	if err != nil {
		return nil, db.Wrap(err, "read audit events")
	}
	names, err := readNames(ctx, tx, rows)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{
			ID: r.ID, OccurredAt: r.OccurredAt, ActorKind: r.ActorKind, ActorID: r.ActorID,
			Action: r.Action, TargetType: r.TargetType, TargetID: r.TargetID, TargetLabel: r.TargetLabel,
			ProjectID: r.ProjectID, ProjectName: nameOf(names, r.ProjectID),
			EnvironmentID: r.EnvironmentID, EnvironmentName: nameOf(names, r.EnvironmentID),
		}
		if r.ActorLabel != "" {
			out[i].ActorLabel = &r.ActorLabel
		}
		if err := json.Unmarshal(r.Changes, &out[i].Changes); err != nil {
			return nil, fmt.Errorf("decode audit changes: %w", err)
		}
	}
	return out, nil
}

// readNames is the current name of each project and environment that rows name and that is not purged, by id.
func readNames(ctx context.Context, tx db.TenantTx, rows []eventRow) (map[string]string, error) {
	p := CurrentNamesParams{TenantID: tx.TenantID(), ProjectIds: []string{}, EnvironmentIds: []string{}}
	for _, r := range rows {
		if r.ProjectID != nil {
			p.ProjectIds = append(p.ProjectIds, *r.ProjectID)
		}
		if r.EnvironmentID != nil {
			p.EnvironmentIds = append(p.EnvironmentIds, *r.EnvironmentID)
		}
	}
	names := map[string]string{}
	if len(p.ProjectIds)+len(p.EnvironmentIds) == 0 {
		return names, nil
	}
	found, err := New(db.Q(tx)).CurrentNames(ctx, p)
	if err != nil {
		return nil, db.Wrap(err, "read audit names")
	}
	for _, f := range found {
		names[f.ID] = f.Name
	}
	return names, nil
}

// nameOf is the name of id in names, nil for no id and for one that is purged.
func nameOf(names map[string]string, id *string) *string {
	if id == nil {
		return nil
	}
	name, ok := names[*id]
	if !ok {
		return nil
	}
	return &name
}
