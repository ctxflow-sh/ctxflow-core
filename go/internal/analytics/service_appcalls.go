package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

func appliedWindowOf(r Range) (from, to time.Time, window AppliedWindow) {
	from, to = r.From.Truncate(time.Millisecond), r.To.Truncate(time.Millisecond)
	return from, to, AppliedWindow{From: wire.ISO(from), To: wire.ISO(to)}
}

// AppCalls is the groups of app traffic received in the window, most calls first: a page of at most maxAppCallGroups
// from `offset`.
func (s *Service) AppCalls(ctx context.Context, c tenant.Context, environmentID string, r Range, offset int) (out AppCallsPage, err error) {
	from, to, window := appliedWindowOf(r)
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		rows, err := loadAppCallGroups(ctx, tx, env, from, to, offset)
		out = appCallsPageOf(window, rows, offset)
		return err
	})
	return out, err
}

// AppCallRows is the calls of one group, newest first (keyset on arrival and span id). A group of transport has no
// calls: the transport is folded under its call.
func (s *Service) AppCallRows(ctx context.Context, c tenant.Context, environmentID string, r Range, key appCallGroupKey, transport bool, p Page) (out AppCallRowsPage, err error) {
	from, to, window := appliedWindowOf(r)
	out = AppCallRowsPage{Window: window, Items: []AppCallRow{}}
	var after *appCallsCursorAt
	if p.Cursor != "" {
		cur, at, ok := decodeAppCallsCursor(p.Cursor)
		if !ok {
			return out, invalidCursor()
		}
		after = &appCallsCursorAt{At: at, ID: cur.ID}
	}
	if transport {
		return out, nil
	}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		entries, err := loadAppCallPage(ctx, tx, env, from, to, key, after, p.Limit+1)
		if err != nil || len(entries) == 0 {
			return err
		}
		shown := entries[:min(len(entries), p.Limit)]
		spans, err := appCallSpansOf(ctx, tx, env, shown)
		if err != nil {
			return err
		}
		out.Items = appCallRowsOf(env.EnvironmentID, spans)
		if len(entries) > p.Limit {
			last := shown[len(shown)-1]
			next := encodeAppCallsCursor(last.ReceivedText, last.ID)
			out.NextCursor = &next
		}
		return nil
	})
	return out, err
}

// appCallSpansOf reads the spans of the entries and the other spans of their traces.
func appCallSpansOf(ctx context.Context, tx db.TenantTx, env db.Environment, entries []appCallPageEntry) (appCallSpans, error) {
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.TraceID
	}
	traces, err := loadDetailTraces(ctx, tx, env, ids)
	if err != nil {
		return appCallSpans{}, err
	}
	// The page rows are the exact span rows the page query chose, not the latest version of each span.
	exact, err := loadAppCallSpans(ctx, tx, env, entries)
	if err != nil {
		return appCallSpans{}, err
	}
	var in appCallSpans
	for _, e := range entries {
		if s := exact[e.ID]; s != nil {
			in.page = append(in.page, s)
		}
	}
	in.related = relatedOf(traces, in.page)
	return in, nil
}
