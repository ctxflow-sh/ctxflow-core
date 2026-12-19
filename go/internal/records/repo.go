package records

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Write is a write of a record as the page lists it.
type Write struct {
	Version   *string
	Writer    string
	WrittenAt string
	TraceID   string
	SpanID    string
	// At is the write time as Postgres prints it, the time of the keyset cursor.
	At  string
	ID  int64
	Pos int32
}

// Summary is the facts of a record over all its writes.
type Summary struct {
	Writes        int
	LastVersion   *string
	LastWrittenAt *string
}

// Read is one read of the record by a tool call.
type Read struct {
	TraceID   string
	SpanID    string
	ToolName  *string
	StartedAt *string
	Version   *string
}

func versionOf(has bool, v string) *string {
	if !has {
		return nil
	}
	return &v
}

func readWrites(ctx context.Context, tx db.TenantTx, env db.Environment, sourceID string, source *string, after *Position, maxRows int32) ([]Write, error) {
	p := RecordWritesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceID: sourceID,
		FloorAt: env.ReceivedFrom(), Source: source, MaxRows: maxRows,
	}
	if after != nil {
		at, _ := ParseTime(after.Time)
		p.HasAfter, p.AfterUs, p.AfterID, p.AfterPos = true, at.UnixMicro(), after.ID, after.Pos
	}
	rows, err := New(db.Q(tx)).RecordWrites(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("records: writes: %w", err)
	}
	out := make([]Write, len(rows))
	for i, r := range rows {
		out[i] = Write{
			Version: versionOf(r.HasVersion, r.Version), Writer: r.Writer, WrittenAt: r.WrittenAt, TraceID: r.TraceID,
			SpanID: r.SpanID, At: r.At, ID: r.ID, Pos: r.Pos,
		}
	}
	return out, nil
}

func readSummary(ctx context.Context, tx db.TenantTx, env db.Environment, sourceID string, source *string) (Summary, error) {
	row, err := New(db.Q(tx)).RecordSummary(ctx, RecordSummaryParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceID: sourceID,
		FloorAt: env.ReceivedFrom(), Source: source,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("records: summary: %w", err)
	}
	s := Summary{Writes: int(row.Writes), LastVersion: versionOf(row.HasLastVersion, row.LastVersion)}
	if row.Writes > 0 {
		s.LastWrittenAt = &row.LastWrittenAt
	}
	return s, nil
}

// readReads are the latest reads (at most MaxReads) and the count of all of them.
func readReads(ctx context.Context, tx db.TenantTx, env db.Environment, sourceID string, source *string) (reads []Read, total int, err error) {
	rows, err := New(db.Q(tx)).RecordReads(ctx, RecordReadsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SourceID: sourceID,
		FloorAt: env.ReceivedFrom(), Source: source, MaxRows: MaxReads,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("records: reads: %w", err)
	}
	for _, r := range rows {
		total = int(r.Total)
		var started *string
		if r.StartedAt != nil {
			text := wire.ISO(*r.StartedAt)
			started = &text
		}
		reads = append(reads, Read{
			TraceID: r.TraceID, SpanID: r.SpanID, ToolName: r.ToolName, StartedAt: started,
			Version: versionOf(r.HasVersion, r.Version),
		})
	}
	return reads, total, nil
}

// readAround is the latest version of every span of the traces, by trace id and span id.
func readAround(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]map[string]Around, error) {
	rows, err := New(db.Q(tx)).SpansAround(ctx, SpansAroundParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
		TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("records: spans around: %w", err)
	}
	out := map[string]map[string]Around{}
	for _, r := range rows {
		if out[r.TraceID] == nil {
			out[r.TraceID] = map[string]Around{}
		}
		out[r.TraceID][r.SpanID] = Around{
			TraceID: r.TraceID, SpanID: r.SpanID, ParentSpanID: r.ParentSpanID, Name: r.Name, Kind: r.Kind, Status: r.Status,
			StartedAt: r.StartedAt, Seq: r.Seq, StepName: r.StepName, StepKind: r.StepKind, StepAttempt: r.StepAttempt,
			ToolName: r.ToolName, ServiceName: r.ServiceName, AppProtocol: r.AppProtocol, AppOperation: r.AppOperation,
			AppTarget: r.AppTarget, AppStatus: r.AppStatusCode,
		}
	}
	return out, nil
}
