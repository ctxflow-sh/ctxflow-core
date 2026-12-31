package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The loaders of the health read: each is one narrowed statement over the chain key and the retention floor.

// withoutNestedLoops runs a read over CTEs that the planner cannot count with nested loops off (it picks a nested loop
// that rescans a CTE per row), with the JIT off too (the planner prices the forbidden nested loop at a huge cost, which
// would make it compile the statement for seconds), then puts both settings back as they were. A failed read leaves the
// transaction aborted, so nothing is put back and the original error is kept.
func withoutNestedLoops(ctx context.Context, tx db.TenantTx, read func() error) error {
	nestedLoops, err := tx.Current(ctx, db.NestedLoops(false))
	if err != nil {
		return err
	}
	jit, err := tx.Current(ctx, db.JIT(false))
	if err != nil {
		return err
	}
	if err := tx.SetLocal(ctx, db.NestedLoops(false), db.JIT(false)); err != nil {
		return err
	}
	if err := read(); err != nil {
		return err
	}
	return tx.SetLocal(ctx, nestedLoops, jit)
}

// receivedDay is the spans or traces received on one UTC day.
type receivedDay struct{ spans, traces int }

// loadReceivedDays is the spans received per UTC day and the traces by the day of their first span in the window.
func loadReceivedDays(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (map[string]*receivedDay, error) {
	rows, err := New(db.Q(tx)).IngestReceivedDays(ctx, IngestReceivedDaysParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to,
	})
	if err != nil {
		return nil, fmt.Errorf("ingest received days: %w", err)
	}
	out := map[string]*receivedDay{}
	for _, r := range rows {
		d := out[r.Day]
		if d == nil {
			d = &receivedDay{}
			out[r.Day] = d
		}
		if r.K == "spans" {
			d.spans = int(r.N)
		} else {
			d.traces = int(r.N)
		}
	}
	return out, nil
}

// loadIngestEver is whether the environment received any span.
func loadIngestEver(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	return db.Queried(ctx, "ingest ever", New(db.Q(tx)).IngestEver, IngestEverParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
}

func queryKeyRejections(ctx context.Context, tx db.TenantTx, env db.Environment) ([]KeyRejectionsRow, error) {
	return db.Queried(ctx, "key rejections", New(db.Q(tx)).KeyRejections, KeyRejectionsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
}

// loadKeyRejections is the last rejection of each key that has one, newest first.
func loadKeyRejections(ctx context.Context, tx db.TenantTx, env db.Environment) ([]KeyLastRejection, error) {
	rows, err := queryKeyRejections(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	out := []KeyLastRejection{}
	for _, r := range rows {
		if r.LastRejectedAt == nil || r.LastRejectionReason == nil {
			continue
		}
		if reason := *r.LastRejectionReason; reason == "revoked" || reason == "wrong_secret" {
			out = append(out, KeyLastRejection{KeyID: r.ID, KeyName: r.Name, At: wire.ISO(*r.LastRejectedAt), Reason: reason})
		}
	}
	return out, nil
}

// loadRunCounts is the runs started in the window per UTC day, and the runs with a span received in the window that
// started outside it.
func loadRunCounts(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (byDay map[string]int, outside int, err error) {
	rows, err := New(db.Q(tx)).RunCountsByDay(ctx, RunCountsByDayParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("run counts: %w", err)
	}
	byDay = make(map[string]int, len(rows))
	for _, r := range rows {
		if r.Day == "" {
			outside = int(r.Runs)
			continue
		}
		byDay[r.Day] = int(r.Runs)
	}
	return byDay, outside, nil
}

// artifactsDeclared is whether the environment declared any artifact, and any document.
func loadArtifactsDeclared(ctx context.Context, tx db.TenantTx, env db.Environment) (found, documents bool, err error) {
	r, err := New(db.Q(tx)).ArtifactsDeclared(ctx, ArtifactsDeclaredParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return false, false, fmt.Errorf("artifacts declared: %w", err)
	}
	return r.Found, r.Documents, nil
}

// kindDay is the artifacts (or versions) first seen in a kind on a UTC day.
type kindDay struct {
	Kind, Day string
	N         int
}

// loadArtifactsFirstSeen is the artifacts first seen in the window, per kind and day.
func loadArtifactsFirstSeen(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]kindDay, error) {
	rows, err := New(db.Q(tx)).ArtifactsFirstSeen(ctx, ArtifactsFirstSeenParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("artifacts first seen: %w", err)
	}
	out := make([]kindDay, len(rows))
	for i, r := range rows {
		out[i] = kindDay{r.Kind, r.Day, int(r.N)}
	}
	return out, nil
}

// loadVersionsFirstSeen is the versions first seen in the window per kind and day, and the documents that got a
// version after their first one.
func loadVersionsFirstSeen(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]kindDay, map[string]bool, error) {
	rows, err := New(db.Q(tx)).ArtifactVersionsFirstSeen(ctx, ArtifactVersionsFirstSeenParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("versions first seen: %w", err)
	}
	out := make([]kindDay, len(rows))
	updated := map[string]bool{}
	for i, r := range rows {
		out[i] = kindDay{r.Kind, r.Day, int(r.N)}
		for _, ref := range r.Updated {
			updated[ref] = true
		}
	}
	return out, updated, nil
}

// loadChunkWrites is the chunk writes and deletes of the index events received in the window, and whether any
// event was received.
func loadChunkWrites(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (ChunkWrites, bool, error) {
	r, err := New(db.Q(tx)).ChunkWritesInRange(ctx, ChunkWritesInRangeParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to,
	})
	if err != nil {
		return ChunkWrites{}, false, fmt.Errorf("chunk writes: %w", err)
	}
	return ChunkWrites{Written: int(r.Written), Deleted: int(r.Deleted)}, r.Found, nil
}

// idComparison is what the re-ingestions of one declared id mode gave: the chunks whose text was written again
// (Repeated), those that kept their chunk id (Kept), and whether some re-ingested chunks carry no text hash (Unhashed).
type idComparison = IDStabilityComparisonsRow

// loadIDComparisons is what the re-ingestions of unchanged source versions in the range gave, per declared id mode.
func loadIDComparisons(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]idComparison, error) {
	var rows []idComparison
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = db.Queried(ctx, "id stability", New(db.Q(tx)).IDStabilityComparisons, IDStabilityComparisonsParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
		})
		return err
	})
	return rows, err
}

// loadChunkWritesEver is whether the environment ever had an index event.
func loadChunkWritesEver(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	return db.Queried(ctx, "chunk writes ever", New(db.Q(tx)).ChunkWritesEver, ChunkWritesEverParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
}

// loadLastActivity is the start of the newest activity span of the environment; nil when none has a start.
func loadLastActivity(ctx context.Context, tx db.TenantTx, env db.Environment) (*time.Time, error) {
	rows, err := New(db.Q(tx)).LastActivity(ctx, LastActivityParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("last activity: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

// loadTurnsByDay is the turns of the window turn set per UTC day of their start, over the days [from, to).
func loadTurnsByDay(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (map[string]int, error) {
	readings, err := loadTurnReadings(ctx, tx, env, turnsRead{from: from, to: to, bucketFrom: from, bucketTo: to})
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(readings))
	for _, r := range readings {
		if !r.isTotal {
			out[r.day] = r.turns
		}
	}
	return out, nil
}

// loadWindowFigures is the rows of the window statement over [from, to): counts of turns and calls, the turns without
// retrieval per agent and the failed tool calls per tool; byDay adds the rows of the units per day and per name.
func loadWindowFigures(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, byDay bool) ([]WindowFiguresRow, error) {
	var rows []WindowFiguresRow
	first, end := rangeDays(from, to)
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = New(db.Q(tx)).WindowFigures(ctx, WindowFiguresParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
			ByDay: byDay, BucketFrom: first, BucketLast: bucketLast(end),
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("window figures: %w", err)
	}
	return rows, nil
}

// loadTraceRoots is the earliest parentless span of each trace.
func loadTraceRoots(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(traceIDs) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).TraceRootSpans(ctx, TraceRootSpansParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(), TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("trace roots: %w", err)
	}
	for _, r := range rows {
		out[r.TraceID] = r.SpanID
	}
	return out, nil
}

// loadAgents is the agents with a turn span received in the window, by id.
func loadAgents(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]AgentRef, error) {
	rows, err := New(db.Q(tx)).ListAgents(ctx, ListAgentsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: env.RaiseToFloor(from), ToAt: to, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	out := make([]AgentRef, len(rows))
	for i, r := range rows {
		var name *string
		if !r.NoName {
			name = &r.Name
		}
		out[i] = agentRefOf(r.ID, name)
	}
	return out, nil
}

// loadLastReceived is when the newest span of the environment was received, nil when none was.
func loadLastReceived(ctx context.Context, tx db.TenantTx, env db.Environment) (*time.Time, error) {
	at, err := New(db.Q(tx)).LastReceived(ctx, LastReceivedParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
	at, found, err := lookup.Found(at, err, "last received span")
	if !found {
		return nil, err
	}
	return &at, nil
}

// countRejectedKeys is the keys whose last rejection is from `from` to before `to`.
func countRejectedKeys(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (int, error) {
	rows, err := queryKeyRejections(ctx, tx, env)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if at := r.LastRejectedAt; at != nil && !at.Before(from) && at.Before(to) {
			n++
		}
	}
	return n, nil
}
