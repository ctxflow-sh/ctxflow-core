package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// The reads of the lineage engine. Every one shows only what was received at or after the retention floor.

// loadLineageChunkWrites is the index writes and deletes of these chunks, with the declared source keys completed from the chunk spans.
func loadLineageChunkWrites(ctx context.Context, tx db.TenantTx, env db.Environment, chunkIDs []string) ([]chunkWrite, error) {
	bodies, err := New(db.Q(tx)).LineageChunkEvents(ctx, LineageChunkEventsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ChunkIds: chunkIDs, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("lineage chunk events: %w", err)
	}
	return jsonx.DecodeAll[chunkWrite](bodies, "lineage chunk events")
}

// loadLineageFirstObserved is the first event time of each of these index names, in microseconds.
func loadLineageFirstObserved(ctx context.Context, tx db.TenantTx, env db.Environment, names []string) (map[string]int64, error) {
	rows, err := New(db.Q(tx)).LineageFirstObserved(ctx, LineageFirstObservedParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Names: names, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("lineage first observed: %w", err)
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Name] = epochMicros(r.FirstAt)
	}
	return out, nil
}

// loadLineageDocumentReads is the parses and deletes of the document sources with these keys.
func loadLineageDocumentReads(ctx context.Context, tx db.TenantTx, env db.Environment, keys []string) ([]documentRead, error) {
	rows, err := New(db.Q(tx)).LineageDocumentSourceEvents(ctx, LineageDocumentSourceEventsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceKeys: keys, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("lineage document source events: %w", err)
	}
	return slicesx.Map(rows, func(r LineageDocumentSourceEventsRow) documentRead { return documentRead(r) }), nil
}

// loadLineageRecordWrites is the writes of the records with these refs.
func loadLineageRecordWrites(ctx context.Context, tx db.TenantTx, env db.Environment, keys []string) ([]lineageRecordWrite, error) {
	rows, err := New(db.Q(tx)).LineageRecordSourceEvents(ctx, LineageRecordSourceEventsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceKeys: keys, Floor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("lineage record source events: %w", err)
	}
	return slicesx.Map(rows, func(r LineageRecordSourceEventsRow) lineageRecordWrite { return lineageRecordWrite(r) }), nil
}

// itemBody is a retrieved item as the slice and probe queries return it.
type itemBody struct {
	TraceID    string          `json:"trace_id"`
	ItemRef    string          `json:"item_ref"`
	Kind       string          `json:"kind"`
	Verifiable bool            `json:"verifiable"`
	Declared   json.RawMessage `json:"declared"`
	T          *float64        `json:"t"`
	StartedAt  *time.Time      `json:"started_at"`
	ReceivedAt *time.Time      `json:"received_at"`
	CallsCut   bool            `json:"calls_cut"`
	CutAt      *time.Time      `json:"cut_at"`
}

// sliceItemOf is the slice item of a row of the slice or probe query.
func sliceItemOf(b itemBody) sliceItem {
	declared := declaredOf(b.Declared)
	item := LineageItem{Kind: b.Kind, ItemRef: b.ItemRef, Verifiable: b.Verifiable, Declared: declared}
	if b.T != nil {
		t := int64(math.Round(*b.T))
		origin := "tool_call"
		item.T, item.TOrigin = &t, &origin
	}
	return sliceItem{LineageItem: item, turn: b.TraceID, occurredAt: b.StartedAt, receivedAt: b.ReceivedAt}
}

// sliceItemsOf decodes the rows of the slice or probe query, and when any row says the read of calls was cut, the
// start of the oldest call that was looked at.
func sliceItemsOf(bodies [][]byte, what string) (items []sliceItem, callsCut bool, cutAt *time.Time, err error) {
	rows, err := jsonx.DecodeAll[itemBody](bodies, what)
	if err != nil {
		return nil, false, nil, err
	}
	items = make([]sliceItem, len(rows))
	for i, r := range rows {
		if r.CallsCut {
			callsCut, cutAt = true, r.CutAt
		}
		items[i] = sliceItemOf(r)
	}
	return items, callsCut, cutAt, nil
}

// sliceRead is the retrieved items of a slice. Truncated is true when the slice has more items, or more tool spans than
// the read looks at; unevaluated is then the latest time of what was left out, nil when no time tells.
type sliceRead struct {
	items       []sliceItem
	truncated   bool
	unevaluated *time.Time
}

// loadSliceItems is the retrieved items of the scope, one per (turn, item): the newest first, at most limit; the read
// looks at callsPerItem times limit tool spans.
func loadSliceItems(ctx context.Context, tx db.TenantTx, env db.Environment, scope StaleContextScope, limit, callsPerItem int) (sliceRead, error) {
	var bodies [][]byte
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		bodies, err = New(db.Q(tx)).LineageSliceItems(ctx, LineageSliceItemsParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Floor: env.ReceivedFrom(),
			FromAt: raisedFrom(env, scope.From), ToAt: scope.To, Agent: scope.Agent,
			CallLimit: int64(callsPerItem*limit + 1), CallBudget: int64(callsPerItem * limit), RowLimit: int64(limit + 1),
		})
		return err
	})
	if err != nil {
		return sliceRead{}, fmt.Errorf("lineage slice items: %w", err)
	}
	items, callsCut, cutAt, err := sliceItemsOf(bodies, "lineage slice items")
	if err != nil {
		return sliceRead{}, err
	}
	out := sliceRead{items: items[:min(len(items), limit)], truncated: len(items) > limit || callsCut, unevaluated: cutAt}
	if len(items) > limit {
		// Items with no start come last: one of them first left out says nothing about a day.
		if at := items[limit].occurredAt; at != nil && (out.unevaluated == nil || at.After(*out.unevaluated)) {
			out.unevaluated = at
		}
	}
	return out, nil
}

// loadProbeItems is the items of the newest tool spans of the scope by arrival, at most limit.
func loadProbeItems(ctx context.Context, tx db.TenantTx, env db.Environment, scope StaleContextScope, limit int) ([]sliceItem, error) {
	bodies, err := New(db.Q(tx)).LineageProbeItems(ctx, LineageProbeItemsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Floor: env.ReceivedFrom(),
		FromAt: raisedFrom(env, scope.From), ToAt: scope.To, Agent: scope.Agent, SpanLimit: int64(limit * 2), RowLimit: int64(limit + 1),
	})
	if err != nil {
		return nil, fmt.Errorf("lineage probe items: %w", err)
	}
	items, _, _, err := sliceItemsOf(bodies, "lineage probe items")
	if err != nil {
		return nil, err
	}
	return items[:min(len(items), limit)], nil
}

// raisedFrom is the start of a window raised to the retention floor; nil stays open.
func raisedFrom(env db.Environment, from *time.Time) *time.Time {
	if from == nil {
		return nil
	}
	raised := env.RaiseToFloor(*from)
	return &raised
}
