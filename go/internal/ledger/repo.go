package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// lockHead creates the chain head when missing, then locks it until the transaction ends.
func lockHead(ctx context.Context, tx db.TenantTx, c Context) (Head, error) {
	q := New(db.Q(tx))
	if err := q.EnsureChainHead(ctx, EnsureChainHeadParams(c)); err != nil {
		return Head{}, fmt.Errorf("ledger: create chain head: %w", err)
	}
	row, err := q.LockChainHead(ctx, LockChainHeadParams(c))
	if err != nil {
		return Head{}, fmt.Errorf("ledger: lock chain head: %w", err)
	}
	return Head(row), nil
}

// knownContent is the content hashes of the given resource and scope events that the chain received on the UTC day of
// receivedAt (an event of an earlier day is not reused: day epoch). It must run under the head lock of the chain.
func knownContent(ctx context.Context, tx db.TenantTx, c Context, receivedAt time.Time, resources, scopes []PreparedEvent) (map[string]struct{}, error) {
	known := map[string]struct{}{}
	dayStart := UTCDayStart(receivedAt)
	for _, group := range []struct {
		kind   string
		events []PreparedEvent
	}{{KindResource, resources}, {KindScope, scopes}} {
		if len(group.events) == 0 {
			continue
		}
		hashes := make([]string, len(group.events))
		for i, e := range group.events {
			hashes[i] = e.ContentHash
		}
		found, err := New(db.Q(tx)).LatestStoredContent(ctx, LatestStoredContentParams{
			Hashes: hashes, TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Kind: group.kind,
		})
		if err != nil {
			return nil, fmt.Errorf("ledger: known content: %w", err)
		}
		for _, r := range found {
			if !r.ReceivedAt.Before(dayStart) {
				known[r.Hash] = struct{}{}
			}
		}
	}
	return known, nil
}

type eventJSON struct {
	Seq         int64           `json:"seq"`
	Kind        string          `json:"kind"`
	EventMS     int64           `json:"event_ms"`
	TraceID     *string         `json:"trace_id"`
	SpanID      *string         `json:"span_id"`
	ContentHash string          `json:"content_hash"`
	Payload     json.RawMessage `json:"payload"`
	Hash        string          `json:"hash"`
	PrevHash    *string         `json:"prev_hash"`
}

// insertEvents inserts the chain rows of an append, in batches. canonical holds the canonical JSON of each row's
// payload by position.
func insertEvents(ctx context.Context, tx db.TenantTx, c Context, rows []NewEvent, canonical []string) error {
	q := New(db.Q(tx))
	for start := 0; start < len(rows); start += InsertBatch {
		end := min(start+InsertBatch, len(rows))
		batch := make([]eventJSON, 0, end-start)
		for i := start; i < end; i++ {
			r := rows[i]
			e := eventJSON{
				Seq: r.Seq, Kind: r.Kind, TraceID: r.TraceID, SpanID: r.SpanID, ContentHash: r.ContentHash,
				Payload: json.RawMessage(canonical[i]), Hash: r.Hash, PrevHash: r.PrevHash,
			}
			if r.EventTime != nil {
				e.EventMS = r.EventTime.UnixMilli()
			}
			batch = append(batch, e)
		}
		text, err := json.Marshal(batch)
		if err != nil {
			return fmt.Errorf("ledger: encode events: %w", err)
		}
		if err := q.InsertEvidenceEvents(ctx, InsertEvidenceEventsParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, ReceivedAt: rows[start].ReceivedAt, Rows: text,
		}); err != nil {
			return fmt.Errorf("ledger: insert events: %w", err)
		}
	}
	return nil
}

// updateHead moves the chain head to (seq, hash).
func updateHead(ctx context.Context, tx db.TenantTx, c Context, head Head) error {
	if err := New(db.Q(tx)).UpdateChainHead(ctx, UpdateChainHeadParams{
		Seq: head.Seq, Hash: head.Hash, TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID,
	}); err != nil {
		return fmt.Errorf("ledger: update chain head: %w", err)
	}
	return nil
}

// countSpans adds count spans received at receivedAt to the month counter of the chain.
func countSpans(ctx context.Context, tx db.TenantTx, c Context, receivedAt time.Time, count int) error {
	month := time.Date(receivedAt.UTC().Year(), receivedAt.UTC().Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	if err := New(db.Q(tx)).AddMonthSpans(ctx, AddMonthSpansParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Month: month, Spans: int64(count),
	}); err != nil {
		return fmt.Errorf("ledger: count spans: %w", err)
	}
	return nil
}

type endUserJSON struct {
	UserRef  string `json:"user_ref"`
	TraceID  string `json:"trace_id"`
	FirstSeq int64  `json:"first_seq"`
}

// saveEndUserTraces inserts the end-user trace lookup rows, in batches; a row that exists is left as it is.
func saveEndUserTraces(ctx context.Context, tx db.TenantTx, c Context, users []EndUserRow) error {
	if len(users) == 0 {
		return nil
	}
	keys, err := json.Marshal(semconv.EndUserKeys())
	if err != nil {
		return fmt.Errorf("ledger: encode end-user keys: %w", err)
	}
	if err := tx.SetLocal(ctx, db.EndUserKeys(string(keys))); err != nil {
		return fmt.Errorf("ledger: set end-user keys: %w", err)
	}
	q := New(db.Q(tx))
	for start := 0; start < len(users); start += InsertBatch {
		end := min(start+InsertBatch, len(users))
		batch := make([]endUserJSON, 0, end-start)
		for _, u := range users[start:end] {
			batch = append(batch, endUserJSON{UserRef: u.UserRef, TraceID: u.TraceID, FirstSeq: u.FirstSeq})
		}
		text, err := json.Marshal(batch)
		if err != nil {
			return fmt.Errorf("ledger: encode end users: %w", err)
		}
		if err := q.InsertEndUserTraces(ctx, InsertEndUserTracesParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Rows: text,
		}); err != nil {
			return fmt.Errorf("ledger: insert end-user traces: %w", err)
		}
	}
	return nil
}

// readPageSize is the rows a verification reads at once.
const readPageSize = 1000

// readFloor is the retention floor a cut stored for the chain, nil when it has none.
func readFloor(ctx context.Context, tx db.TenantTx, c Context) (*Floor, error) {
	row, err := New(db.Q(tx)).ChainFloor(ctx, ChainFloorParams(c))
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: read floor: %w", err)
	}
	return &Floor{Seq: row.Seq, Hash: row.Hash, ReceivedAt: row.ReceivedAt}, nil
}

// readPage is the next page of stored rows after afterSeq, by seq.
func readPage(ctx context.Context, tx db.TenantTx, c Context, afterSeq int64) ([]StoredEvent, error) {
	rows, err := New(db.Q(tx)).ChainPage(ctx, ChainPageParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, AfterSeq: afterSeq, PageSize: readPageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("ledger: read page: %w", err)
	}
	out := make([]StoredEvent, len(rows))
	for i, r := range rows {
		out[i] = StoredEvent(r)
	}
	return out, nil
}

// readHead is the stored head of the chain; the zero Head when it has none.
func readHead(ctx context.Context, tx db.TenantTx, c Context) (Head, error) {
	row, err := New(db.Q(tx)).ChainHead(ctx, ChainHeadParams(c))
	if errors.Is(err, db.ErrNoRows) {
		return Head{}, nil
	}
	if err != nil {
		return Head{}, fmt.Errorf("ledger: read head: %w", err)
	}
	return Head(row), nil
}

// verifyTimeoutMessage is what a verification that ran past the statement timeout tells the caller.
const verifyTimeoutMessage = "The chain is too long to verify in one request; the check ran past the time limit"

// verifyTimeout turns a statement timeout or the total deadline of the check into the declared UNAVAILABLE, keeping err
// for the log; any other error passes through (a client that went away is a cancellation, not a timeout).
func verifyTimeout(err error) error {
	if db.IsStatementTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(apierr.New(apierr.Unavailable, verifyTimeoutMessage), err)
	}
	return err
}
