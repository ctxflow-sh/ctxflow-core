package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// pageRange is what narrows a read of events: the seq range [SeqFrom, SeqTo) (SeqTo nil: up to the head) and the
// received-time window [ReceivedFrom, ReceivedTo). The seq range is the one an index narrows by; the window is the
// exact filter inside it.
type pageRange struct {
	SeqFrom      int64
	SeqTo        *int64
	ReceivedFrom time.Time
	ReceivedTo   time.Time
}

// pageParams are the parameters of the two page queries (they share one shape).
func pageParams(c Context, r pageRange, limit int32) LedgerEventsOlderParams {
	return LedgerEventsOlderParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, SeqFrom: r.SeqFrom, SeqTo: r.SeqTo,
		ReceivedFrom: r.ReceivedFrom, ReceivedTo: r.ReceivedTo, RowLimit: limit,
	}
}

// readOlder is up to limit readable events of the range, newest first.
func readOlder(ctx context.Context, tx db.TenantTx, c Context, r pageRange, limit int32) ([]EventSummary, error) {
	rows, err := New(db.Q(tx)).LedgerEventsOlder(ctx, pageParams(c, r, limit))
	if err != nil {
		return nil, fmt.Errorf("ledger: read events: %w", err)
	}
	return summariesOf(rows), nil
}

// summariesOf maps the stored rows of a page.
func summariesOf(rows []LedgerEventsOlderRow) []EventSummary {
	out := make([]EventSummary, len(rows))
	for i, e := range rows {
		out[i] = summaryOf(e.Seq, e.Kind, e.Hash, e.PrevHash, e.ContentHash, e.ReceivedAt, e.EventTime, e.TraceID, e.SpanID, e.RedactedAt)
	}
	return out
}

// readNewer is up to limit readable events of the range, oldest first.
func readNewer(ctx context.Context, tx db.TenantTx, c Context, r pageRange, limit int32) ([]EventSummary, error) {
	rows, err := New(db.Q(tx)).LedgerEventsNewer(ctx, LedgerEventsNewerParams(pageParams(c, r, limit)))
	if err != nil {
		return nil, fmt.Errorf("ledger: read events: %w", err)
	}
	older := make([]LedgerEventsOlderRow, len(rows))
	for i, e := range rows {
		older[i] = LedgerEventsOlderRow(e)
	}
	return summariesOf(older), nil
}

// readFirstReceivedFrom is the seq of the first readable event of the range received at or after at, nil when there
// is none.
func readFirstReceivedFrom(ctx context.Context, tx db.TenantTx, c Context, at time.Time, seqFrom int64, seqTo *int64) (*int64, error) {
	seq, err := New(db.Q(tx)).LedgerFirstReceivedFrom(ctx, LedgerFirstReceivedFromParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, ReceivedFrom: at, SeqFrom: seqFrom, SeqTo: seqTo,
	})
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: find event by time: %w", err)
	}
	return &seq, nil
}

// eventKey names one event: by seq or by hash (exactly one is set).
type eventKey struct {
	Seq  *int64
	Hash *string
}

// readEvent is the readable event of the key, nil when there is none: it does not exist, it is at or below the stored
// floor (floorSeq), received before receivedFrom, or of a trace with a pending end-user erasure.
func readEvent(ctx context.Context, tx db.TenantTx, c Context, key eventKey, floorSeq int64, receivedFrom time.Time) (*Event, error) {
	q := New(db.Q(tx))
	var row LedgerEventBySeqRow
	var err error
	if key.Hash != nil {
		var byHash LedgerEventByHashRow
		byHash, err = q.LedgerEventByHash(ctx, LedgerEventByHashParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Hash: *key.Hash, FloorSeq: floorSeq, ReceivedFrom: receivedFrom,
		})
		row = LedgerEventBySeqRow(byHash)
	} else {
		row, err = q.LedgerEventBySeq(ctx, LedgerEventBySeqParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Seq: *key.Seq, FloorSeq: floorSeq, ReceivedFrom: receivedFrom,
		})
	}
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: read event: %w", err)
	}
	e := Event{
		EventSummary: summaryOf(row.Seq, row.Kind, row.Hash, row.PrevHash, row.ContentHash, row.ReceivedAt, row.EventTime, row.TraceID, row.SpanID, row.RedactedAt),
		NextHash:     row.NextHash, Payload: row.Payload,
	}
	e.ResourceHash, e.ScopeHash = spanLinks(e.Kind, e.Redacted, row.Payload)
	if e.Kind == KindSpan && !e.Redacted {
		e.TraceRef, e.SpanRef = row.SpanTraceRef, row.SpanRef
	}
	return &e, nil
}

// readTimeline is the events received in [from, to) per bucket (numbered from 1 by their start in bounds), over the
// events after the stored floor.
func readTimeline(ctx context.Context, tx db.TenantTx, c Context, bounds []time.Time, from, to time.Time, floorSeq int64) (map[int]int64, error) {
	text, err := json.Marshal(bounds)
	if err != nil {
		return nil, fmt.Errorf("ledger: encode bucket bounds: %w", err)
	}
	rows, err := New(db.Q(tx)).LedgerTimeline(ctx, LedgerTimelineParams{
		Bounds: text, TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID,
		ReceivedFrom: from, ReceivedTo: to, FloorSeq: floorSeq,
	})
	if err != nil {
		return nil, fmt.Errorf("ledger: read timeline: %w", err)
	}
	counts := make(map[int]int64, len(rows))
	for _, r := range rows {
		counts[int(r.Bucket)] = r.Events
	}
	return counts, nil
}
