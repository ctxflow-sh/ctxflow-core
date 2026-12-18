// Package records reads one record of an environment: its writes (the data.write spans that name it), the steps
// around each write, the request it served and the turns that read it. The reference is server/analytics/record-detail.
package records

import (
	"context"
	"errors"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// Service holds the use cases of the records module.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that reads from pool.
func NewService(pool *db.Pool) *Service { return &Service{pool: pool} }

// Query names a record and a page of its writes. Source is the declared data source ("" for none) and ID the record
// id, both as stored.
type Query struct {
	Source string
	ID     string
	Cursor string
	Limit  int32
}

// Detail returns the record, or NOT_FOUND when nothing wrote or read it (first page).
func (s *Service) Detail(ctx context.Context, t tenant.Context, environmentID string, q Query) (out Detail, err error) {
	var after *Position
	if q.Cursor != "" {
		p, err := DecodeCursor(q.Cursor)
		if errors.Is(err, ErrInvalidCursor) {
			return Detail{}, apierr.NewValidation([]apierr.ValidationIssue{})
		}
		after = &p
	}
	err = db.WithEnvironment(ctx, s.pool, t.TenantID, t.ProjectID, environmentID, db.EnvironmentOptions{},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			if err := tx.SetLocal(ctx, db.CustomPlans()); err != nil {
				return err
			}
			out, err = detail(ctx, tx, env, q, after)
			return err
		})
	return out, err
}

// page is what one read of a record gathers before it is assembled.
type page struct {
	writes  []Write
	summary *Summary
	reads   []Read
	total   int
}

func gather(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, sourceID string, source *string, after *Position) (page, error) {
	var p page
	var err error
	if p.writes, err = readWrites(ctx, tx, env, sourceID, source, after, q.Limit+1); err != nil {
		return p, err
	}
	if after != nil {
		return p, nil
	}
	sum, err := readSummary(ctx, tx, env, sourceID, source)
	if err != nil {
		return p, err
	}
	p.summary = &sum
	p.reads, p.total, err = readReads(ctx, tx, env, sourceID, source)
	return p, err
}

func detail(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, after *Position) (Detail, error) {
	var source *string
	sourceID := q.ID
	if q.Source != "" {
		source = &q.Source
		sourceID = q.Source + "/" + q.ID
	}
	p, err := gather(ctx, tx, env, q, sourceID, source, after)
	if err != nil {
		return Detail{}, err
	}
	if p.summary != nil && p.summary.Writes == 0 && len(p.reads) == 0 {
		return Detail{}, apierr.NewNotFound("Record not found")
	}
	shown := p.writes[:min(len(p.writes), int(q.Limit))]
	traceIDs := traceIDsOf(shown, p.reads)
	around, err := readAround(ctx, tx, env, traceIDs)
	if err != nil {
		return Detail{}, err
	}
	labels, err := trace.LabelTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return Detail{}, err
	}
	a := assembler{env: env.EnvironmentID, around: around, labels: labels}
	out := Detail{
		EnvironmentID: env.EnvironmentID, SourceID: sourceID, Source: q.Source, ID: q.ID,
		Versions: Versions{Items: make([]RecordWrite, len(shown))},
	}
	for i, w := range shown {
		out.Versions.Items[i] = a.write(w)
	}
	if len(p.writes) > int(q.Limit) {
		last := shown[len(shown)-1]
		cursor := EncodeCursor(Position{Time: last.At, ID: last.ID, Pos: last.Pos})
		out.Versions.NextCursor = &cursor
	}
	if p.summary != nil {
		sum := a.summary(*p.summary, p.reads, p.total)
		out.Summary = &sum
	}
	return out, nil
}

func traceIDsOf(writes []Write, reads []Read) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, w := range writes {
		add(w.TraceID)
	}
	for _, r := range reads {
		add(r.TraceID)
	}
	return ids
}

// assembler builds the read model of a page from what was read around it.
type assembler struct {
	env    string
	around map[string]map[string]Around
	labels map[string]trace.Labels
}

type turnFact struct {
	ref       string
	startedAt *time.Time
}

// turnOf is the turn of a span in a trace, nil when it has none.
func (a assembler) turnOf(traceID, spanID string) *turnFact {
	labels, ok := a.labels[traceID]
	if !ok {
		return nil
	}
	turnSpan := labels.Spans[spanID].Turn.Value
	if turnSpan == nil {
		return nil
	}
	for _, t := range labels.Turns {
		if t.TurnSpanID == *turnSpan {
			return &turnFact{ref: trace.TurnRefOf(traceID, t.TurnSpanID), startedAt: t.StartedAt}
		}
	}
	return nil
}

func (a assembler) step(s Around) Step {
	name := s.Name
	if s.StepName != nil {
		name = *s.StepName
	}
	return Step{Name: name, Status: outcome(s), Attempt: s.StepAttempt, Span: trace.SpanLinkOf(a.env, s.TraceID, s.SpanID)}
}

func outcome(s Around) string {
	if s.Failed() {
		return "failed"
	}
	return "ok"
}

func (a assembler) steps(spans []Around) []Step {
	out := make([]Step, len(spans))
	for i, s := range spans {
		out[i] = a.step(s)
	}
	return out
}

func (a assembler) write(w Write) RecordWrite {
	spans := a.around[w.TraceID]
	ancestors := AncestorsOf(spans, w.SpanID)
	link := trace.SpanLinkOf(a.env, w.TraceID, w.SpanID)
	out := RecordWrite{
		Version: w.Version, WrittenAt: w.WrittenAt, Writer: w.Writer, Span: &link,
		StepsAbove: a.steps(StepsAbove(ancestors)), StepsBelow: a.steps(StepsBelow(spans, w.SpanID)),
	}
	if self, ok := spans[w.SpanID]; ok {
		status := outcome(self)
		out.Status = &status
	}
	if turn := a.turnOf(w.TraceID, w.SpanID); turn != nil {
		out.Turn = &WriteTurn{Ref: turn.ref, Tool: ToolAbove(ancestors)}
	}
	if o := OriginOf(ancestors); o != nil {
		out.Origin = &WriteOrigin{
			Protocol: o.Protocol, Method: o.Method, Target: o.Target, StatusCode: o.StatusCode,
			Service: o.Span.ServiceName, Failed: o.Span.Failed(), OutsideCall: true,
			Span: trace.SpanLinkOf(a.env, o.Span.TraceID, o.Span.SpanID),
		}
	}
	return out
}

func (a assembler) summary(s Summary, reads []Read, total int) RecordSummary {
	items := make([]RecordRead, 0, len(reads))
	for _, r := range reads {
		turn := a.turnOf(r.TraceID, r.SpanID)
		if turn == nil {
			continue
		}
		readAt := r.StartedAt
		if turn.startedAt != nil {
			text := turn.startedAt.UTC().Format("2006-01-02T15:04:05.000Z")
			readAt = &text
		}
		if readAt == nil {
			continue
		}
		tool := ""
		if r.ToolName != nil {
			tool = *r.ToolName
		}
		items = append(items, RecordRead{TurnRef: turn.ref, Tool: tool, ReadAt: *readAt, Version: r.Version})
	}
	out := RecordSummary{
		LatestVersion: s.LastVersion, LastWrittenAt: s.LastWrittenAt, WriteCount: s.Writes,
		Reads: Reads{Total: total, Items: items},
	}
	if len(items) > 0 {
		out.LastReadAt = &items[0].ReadAt
	}
	return out
}
