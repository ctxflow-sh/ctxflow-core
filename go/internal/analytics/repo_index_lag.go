package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The kinds of row of the index lag history.
const (
	historyWrite  = "write"
	historyIndex  = "index"
	historySource = "source"
)

// loadHasNamedUpsert is whether an upsert that names its source was received.
func loadHasNamedUpsert(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	return db.Queried(ctx, "named upsert", New(db.Q(tx)).HasNamedUpsert, HasNamedUpsertParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
}

// loadIndexLag is the writes and reads the index lag of [from, to) is computed from: the history of the writes, then
// the parses of the sources written or parsed in the range.
func loadIndexLag(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (indexLagInput, error) {
	in := indexLagInput{indexFirst: map[string]time.Time{}, from: env.RaiseToFloor(from), to: to}
	var rows []IndexLagHistoryRow
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = db.Queried(ctx, "index lag history", New(db.Q(tx)).IndexLagHistory, IndexLagHistoryParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: in.from, ToAt: to, FloorAt: env.ReceivedFrom(),
		})
		return err
	})
	if err != nil {
		return in, err
	}
	parsed := []string{}
	for _, r := range rows {
		switch r.Kind {
		case historyWrite:
			in.writes = append(in.writes, versionWrite{index: r.IndexName, run: r.RunRef, sourceID: r.SourceID, hash: r.VersionHash, label: r.VersionLabel, at: r.WrittenAt, seq: r.Seq})
		case historyIndex:
			in.indexFirst[r.IndexName] = r.WrittenAt
		case historySource:
			parsed = append(parsed, r.SourceID)
		}
	}
	sources := changedSources(parsed, in.writes, in.from, to)
	if len(sources) == 0 {
		return in, nil
	}
	parses, err := db.Queried(ctx, "source parses", New(db.Q(tx)).SourceParses, SourceParsesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FloorAt: env.ReceivedFrom(), SourceIds: sources, ToAt: to,
	})
	if err != nil {
		return in, err
	}
	for _, p := range parses {
		in.reads = append(in.reads, versionRead{index: p.IndexName, sourceID: p.SourceID, hash: p.VersionHash, label: p.VersionLabel, modifiedAt: p.ModifiedAt, at: p.ReadAt, lastAt: p.LastReadAt, seq: p.Seq})
	}
	return in, nil
}
