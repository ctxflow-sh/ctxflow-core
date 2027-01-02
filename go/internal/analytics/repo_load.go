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
// and carries its latency; without it only the turns that start on those days count. With a period the turns are
// counted per bucket of the time they were received instead of per day.
type turnsRead struct {
	from, to             time.Time
	bucketFrom, bucketTo time.Time
	wholeRange           bool
	period               time.Duration
}

// turnListDim marks the row of the turns statement that carries the list of agent turns.
const turnListDim = "turns"

// turnsByDayRows runs the turns statement; listTurns adds the row with the agent turns of the window.
func turnsByDayRows(ctx context.Context, tx db.TenantTx, env db.Environment, q turnsRead, listTurns bool) ([]TurnsByDayRow, error) {
	rows, err := New(db.Q(tx)).TurnsByDay(ctx, TurnsByDayParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(q.from), ToAt: q.to, FloorAt: env.ReceivedFrom(),
		BucketFrom: q.bucketFrom, BucketLast: bucketLast(q.bucketTo), WholeRange: q.wholeRange, ListTurns: listTurns,
		BucketSeconds: bucketSeconds(q.period),
	})
	if err != nil {
		return nil, fmt.Errorf("turns by day: %w", err)
	}
	return rows, nil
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
		rows, err = turnsByDayRows(ctx, tx, env, q, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]turnReading, len(rows))
	for i, r := range rows {
		out[i] = turnReading{
			isTotal: r.IsTotal, day: r.Day, turns: int(r.Turns), dim: r.Dim, key: r.Key, name: r.Name,
			latency: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
		}
	}
	return out, nil
}

// loadAgentTurns is the agent turns received in [from, to) and callerMargin around it, sub-agents apart, as the JSON
// list the model call statement places its calls with.
func loadAgentTurns(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]byte, error) {
	// An empty day bucket: no turn is counted, only listed.
	q := turnsRead{from: from.Add(-callerMargin), to: to.Add(callerMargin), bucketFrom: to, bucketTo: from}
	rows, err := turnsByDayRows(ctx, tx, env, q, true)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Dim == turnListDim && r.TurnList != nil {
			return r.TurnList, nil
		}
	}
	return []byte("[]"), nil
}

// loadCallReadings is the model calls received in the window [from, to): in total, per UTC day, per provider and model,
// and per provider, model and day. With groupBy (groupByAgent or "service") they also come per group and per group
// and day. The window starts no earlier than the retention floor. With a period the days are instead the buckets of the
// time the calls were received.
func loadCallReadings(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, groupBy string, period time.Duration) ([]callReading, error) {
	var rows []ModelCallFiguresRow
	first, end := rangeDays(from, to)
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		turns := []byte("[]")
		if groupBy == groupByAgent {
			if turns, err = loadAgentTurns(ctx, tx, env, from, to); err != nil {
				return err
			}
		}
		rows, err = New(db.Q(tx)).ModelCallFigures(ctx, ModelCallFiguresParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(), BucketFrom: first, BucketLast: bucketLast(end),
			GroupBy: groupBy, TurnList: turns, BucketSeconds: bucketSeconds(period),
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
			byGroup: r.ByGroup, groupKey: r.GroupKey, groupName: r.GroupName,
			latency: latencyReadingOf(r.Measured, r.MinMs, r.AvgMs, r.MaxMs, r.P95Ms, r.P99Ms),
			tokens: tokensReading{
				measured: int(r.WithTokens), withIn: int(r.WithTokensIn), in: int(r.TokensIn),
				withOut: int(r.WithTokensOut), out: int(r.TokensOut),
			},
		}
	}
	return out, nil
}
