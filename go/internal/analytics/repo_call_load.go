package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The loaders of the tool call, app call and context reads.

// callerMargin is how far around the window a load read looks for the span that encloses a call: the parent of an app
// call, the agent span of a model call. It ends, and so arrives, after the calls inside it.
const callerMargin = time.Hour

// The units of the window statement's rows per day.
const (
	unitTurn      = "unit_turn"
	unitTool      = "unit_tool"
	unitRetrieval = "unit_retrieval"
)

// unitReading is the units of one kind of the window: of a name (byName), of a day (byDay) or of neither, and how many
// of them are bad: turns answered without retrieval, calls that failed.
type unitReading struct {
	callGroupReading
	unit string
	bad  int
}

// loadUnitReadings is the turns, tool calls and retrieval calls received in [from, to), per day and per name, as Health
// counts them. With a period the days are instead the buckets of the time the units were received.
func loadUnitReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, period time.Duration) ([]unitReading, error) {
	rows, err := loadWindowFigures(ctx, tx, env, from, to, true, period)
	if err != nil {
		return nil, err
	}
	var out []unitReading
	for _, r := range rows {
		if r.K != unitTurn && r.K != unitTool && r.K != unitRetrieval {
			continue
		}
		out = append(out, unitReading{
			unit: r.K, bad: int(r.Bad),
			byName: r.ByName, byDay: r.ByDay, name: textOr(r.Tool, ""), day: r.Day, calls: int(r.N),
			latency: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
		})
	}
	return out, nil
}

// loadAppCallReadings is the app calls received in [from, to): in total, per UTC day and per protocol. The window
// starts no earlier than the retention floor.
func loadAppCallReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]callGroupReading, error) {
	var rows []AppCallFiguresRow
	first, end := rangeDays(from, to)
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = New(db.Q(tx)).AppCallFigures(ctx, AppCallFiguresParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(from), ToAt: to, BucketFrom: first, BucketLast: bucketLast(end),
			NearFrom: env.RaiseToFloor(from.Add(-callerMargin)), NearTo: to.Add(callerMargin),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("app call figures: %w", err)
	}
	out := make([]callGroupReading, len(rows))
	for i, r := range rows {
		out[i] = callGroupReading{
			byName: r.ByProtocol, byDay: r.ByDay, name: r.Protocol, day: r.Day, calls: int(r.Calls),
			latency: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
		}
	}
	return out, nil
}
