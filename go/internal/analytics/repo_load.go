package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The loaders of the load reads: the turns and the model calls of a window, each one narrowed statement.

// turnsRead is what a read of the turns takes: the spans received in [from, to), and the days of [bucketFrom,
// bucketTo) they are counted on. With wholeRange every turn of the window counts (one outside the days has no day)
// and carries its latency; without it only the turns that start on those days count.
type turnsRead struct {
	from, to             time.Time
	bucketFrom, bucketTo time.Time
	wholeRange           bool
}

// bucketLast is the last instant before t at the precision of the database.
func bucketLast(t time.Time) time.Time { return t.Add(-time.Microsecond) }

// rangeDays is the start of the first UTC day that [from, to) touches and the end of the last one.
func rangeDays(from, to time.Time) (first, end time.Time) {
	return dayStart(from), dayStart(bucketLast(to)).Add(dayDuration)
}

// loadTurnReadings is the turns of the window turn set per UTC day and in total. The window starts no earlier than the
// retention floor.
func loadTurnReadings(ctx context.Context, tx db.TenantTx, env db.Environment, q turnsRead) ([]turnReading, error) {
	var rows []TurnsByDayRow
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = New(db.Q(tx)).TurnsByDay(ctx, TurnsByDayParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(q.from), ToAt: q.to, FloorAt: env.ReceivedFrom(),
			BucketFrom: q.bucketFrom, BucketLast: bucketLast(q.bucketTo), WholeRange: q.wholeRange,
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("turns by day: %w", err)
	}
	out := make([]turnReading, len(rows))
	for i, r := range rows {
		out[i] = turnReading{
			isTotal: r.IsTotal, day: r.Day, turns: int(r.Turns),
			latency: latencyReading{measured: int(r.Measured), min: r.MinMs, avg: r.AvgMs, max: r.MaxMs, p95: r.P95Ms, p99: r.P99Ms},
		}
	}
	return out, nil
}

// loadCallReadings is the model calls received in the window [from, to): in total, per UTC day, per provider and model,
// and per provider, model and day. The window starts no earlier than the retention floor.
func loadCallReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]callReading, error) {
	var rows []ModelCallFiguresRow
	first, end := rangeDays(from, to)
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = New(db.Q(tx)).ModelCallFigures(ctx, ModelCallFiguresParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(), BucketFrom: first, BucketLast: bucketLast(end),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("model call figures: %w", err)
	}
	out := make([]callReading, len(rows))
	for i, r := range rows {
		out[i] = callReading{
			byModel: r.ByModel, byDay: r.ByDay, day: r.Day, provider: r.Provider, model: r.Model, calls: int(r.Calls),
			latency: latencyReading{measured: int(r.Measured), min: r.MinMs, avg: r.AvgMs, max: r.MaxMs, p95: r.P95Ms, p99: r.P99Ms},
			tokens: tokensReading{
				measured: int(r.WithTokens), withIn: int(r.WithTokensIn), in: int(r.TokensIn),
				withOut: int(r.WithTokensOut), out: int(r.TokensOut),
			},
		}
	}
	return out, nil
}
