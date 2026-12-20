package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
)

// loadAppCallGroups is a page of the groups of app traffic received in [from, to), most calls first.
func loadAppCallGroups(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, offset int) ([]appCallGroupRow, error) {
	bodies, err := New(db.Q(tx)).AppCallGroups(ctx, AppCallGroupsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, WindowFrom: from, WindowTo: to,
		ReceivedFloor: env.ReceivedFrom(), RowLimit: maxAppCallGroups, RowOffset: int64(offset),
	})
	if err != nil {
		return nil, fmt.Errorf("app call groups: %w", err)
	}
	return jsonx.DecodeAll[appCallGroupRow](bodies, "app call groups")
}

// appCallGroupKey names a group of calls: an absent key is a null column.
type appCallGroupKey struct {
	Protocol                string
	Service, Host, Template *string
}

// appCallPageEntry is the span row of a call of a page and the arrival as Postgres prints it.
type appCallPageEntry struct {
	ID           int64
	TraceID      string
	ReceivedText string
}

// loadAppCallPage is up to limit span rows of the calls of a group, newest arrival first from `after`.
func loadAppCallPage(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, key appCallGroupKey, after *appCallsCursorAt, limit int) ([]appCallPageEntry, error) {
	p := AppCallPageParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, WindowFrom: from, WindowTo: to,
		ReceivedFloor: env.ReceivedFrom(), Protocol: key.Protocol, RowLimit: int64(limit),
	}
	p.HasService, p.Service = key.Service != nil, textOr(key.Service, "")
	p.HasHost, p.Host = key.Host != nil, textOr(key.Host, "")
	p.HasTemplate, p.Template = key.Template != nil, textOr(key.Template, "")
	if after != nil {
		p.HasAfter, p.AfterTime, p.AfterID = true, after.At, after.ID
	}
	rows, err := New(db.Q(tx)).AppCallPage(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("app call page: %w", err)
	}
	out := make([]appCallPageEntry, len(rows))
	for i, r := range rows {
		out[i] = appCallPageEntry(r)
	}
	return out, nil
}

// appCallsCursorAt is a keyset position: the arrival instant and the span row id.
type appCallsCursorAt struct {
	At time.Time
	ID int64
}

// loadAppCallSpans is the exact span rows of the entries by row id.
func loadAppCallSpans(ctx context.Context, tx db.TenantTx, env db.Environment, entries []appCallPageEntry) (map[int64]*DetailSpan, error) {
	ids := make([]int64, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	rows, err := New(db.Q(tx)).AppCallSpansByID(ctx, AppCallSpansByIDParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Ids: ids, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("app call spans: %w", err)
	}
	out := make(map[int64]*DetailSpan, len(rows))
	for _, r := range rows {
		s := detailSpanOf(DetailSpansRow(r))
		out[s.ID] = &s
	}
	return out, nil
}
