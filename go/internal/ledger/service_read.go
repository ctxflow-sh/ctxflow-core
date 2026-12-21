package ledger

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// chainState is where the chain of an environment stands in one read.
type chainState struct {
	head  Head
	floor *Floor
	// floorSeq is the seq of the stored floor, 0 for a chain never cut: events at or below it are not readable.
	floorSeq int64
}

func loadChainState(ctx context.Context, tx db.TenantTx, c Context) (chainState, error) {
	floor, err := readFloor(ctx, tx, c)
	if err != nil {
		return chainState{}, err
	}
	head, err := readHead(ctx, tx, c)
	if err != nil {
		return chainState{}, err
	}
	st := chainState{head: head, floor: floor}
	if floor != nil {
		st.floorSeq = floor.Seq
	}
	return st, nil
}

// readEnvironment runs fn in one snapshot of the environment.
func (s *Service) readEnvironment(ctx context.Context, tenantID, limitProjectID, environmentID string, fn func(ctx context.Context, tx db.TenantTx, env db.Environment, c Context) error) error {
	return db.WithEnvironment(ctx, s.pool, tenantID, limitProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			return fn(ctx, tx, env, Context{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID})
		})
}

// invalidRead turns the error of a rule into the 400 of the contract.
func invalidRead(err error) error {
	if bad, ok := errors.AsType[*InvalidReadError](err); ok {
		return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{bad.Field}, Message: bad.Reason}})
	}
	return err
}

// ListEvents is a page of the events of an environment, newest first, that a caller may read: after the stored floor,
// received at or after the retention start and not of a trace with a pending end-user erasure. Every read starts from
// an index range: the seq range of the window, then the page.
func (s *Service) ListEvents(ctx context.Context, tenantID, limitProjectID, environmentID string, raw RawEventsQuery) (EventsPage, error) {
	var page EventsPage
	err := s.readEnvironment(ctx, tenantID, limitProjectID, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, c Context) error {
		q, err := ParseEventsQuery(raw)
		if err != nil {
			return invalidRead(err)
		}
		st, err := loadChainState(ctx, tx, c)
		if err != nil {
			return err
		}
		page = EventsPage{Events: []EventSummary{}, Head: st.head, Floor: st.floor, RetentionFrom: env.Floor}
		base, ok, err := windowRange(ctx, tx, c, env, st, q)
		if err != nil || !ok {
			return err
		}
		return fillPage(ctx, tx, c, &page, base, q)
	})
	return page, err
}

// windowRange is the range of the chain that the query may read: after the stored floor, inside the window and the
// retention start. The first readable event at or after the start of the window, and the one at or after its end,
// are two probes of the received-time index; they turn the window into a seq range. ok is false when nothing is
// readable.
func windowRange(ctx context.Context, tx db.TenantTx, c Context, env db.Environment, st chainState, q EventsQuery) (pageRange, bool, error) {
	r := pageRange{SeqFrom: st.floorSeq + 1, ReceivedFrom: env.ReceivedFrom(), ReceivedTo: maxTime}
	if q.From != nil {
		r.ReceivedFrom = env.RaiseToFloor(*q.From)
	}
	if q.To != nil {
		r.ReceivedTo = *q.To
	}
	if env.Floor != nil || q.From != nil {
		first, err := readFirstReceivedFrom(ctx, tx, c, r.ReceivedFrom, r.SeqFrom, nil)
		if err != nil || first == nil {
			return r, false, err
		}
		r.SeqFrom = *first
	}
	if q.To != nil {
		end, err := readFirstReceivedFrom(ctx, tx, c, r.ReceivedTo, r.SeqFrom, nil)
		if err != nil {
			return r, false, err
		}
		r.SeqTo = end
	}
	return r, true, nil
}

// capBelow is the lower of an exclusive upper bound that may be absent and seq.
func capBelow(bound *int64, seq int64) *int64 {
	if bound != nil && *bound < seq {
		return bound
	}
	return &seq
}

// startOf is the direction and the range a page reads, inside the range of the window.
func startOf(ctx context.Context, tx db.TenantTx, c Context, base pageRange, q EventsQuery) (Direction, pageRange, error) {
	r := base
	switch {
	case q.Cursor != "":
		dir, seq, err := DecodeCursor(c.EnvironmentID, q)
		if err != nil {
			return "", r, invalidRead(err)
		}
		if dir == Newer {
			r.SeqFrom = max(r.SeqFrom, seq+1)
			return dir, r, nil
		}
		r.SeqTo = capBelow(r.SeqTo, seq)
	case q.At != nil:
		return startAt(ctx, tx, c, base, *q.At)
	case q.AtTime != nil:
		seq, err := readFirstReceivedFrom(ctx, tx, c, laterOf(*q.AtTime, base.ReceivedFrom), base.SeqFrom, base.SeqTo)
		if err != nil {
			return "", r, err
		}
		if seq != nil {
			r.SeqTo = capBelow(r.SeqTo, *seq+1)
		}
	}
	return Older, r, nil
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// fillPage reads the page of the query inside base and sets its events and cursors.
func fillPage(ctx context.Context, tx db.TenantTx, c Context, page *EventsPage, base pageRange, q EventsQuery) error {
	dir, r, err := startOf(ctx, tx, c, base, q)
	if err != nil {
		return err
	}
	var events []EventSummary
	var more bool
	if dir == Older {
		events, more, err = readOlderPage(ctx, tx, c, r, q.Limit)
	} else {
		events, more, err = readNewerPage(ctx, tx, c, r, q.Limit)
	}
	if err != nil || len(events) == 0 {
		return err
	}
	page.Events = events
	newest, oldest := events[0].Seq, events[len(events)-1].Seq
	var hasOlder, hasNewer bool
	if dir == Older {
		hasOlder = more
		hasNewer, err = existsInRange(ctx, tx, c, pageRange{SeqFrom: max(base.SeqFrom, newest+1), SeqTo: base.SeqTo, ReceivedFrom: base.ReceivedFrom, ReceivedTo: base.ReceivedTo})
	} else {
		hasNewer = more
		hasOlder, err = existsInRange(ctx, tx, c, pageRange{SeqFrom: base.SeqFrom, SeqTo: capBelow(base.SeqTo, oldest), ReceivedFrom: base.ReceivedFrom, ReceivedTo: base.ReceivedTo})
	}
	if err != nil {
		return err
	}
	if hasOlder {
		cur := EncodeCursor(c.EnvironmentID, q, Older, oldest)
		page.OlderCursor = &cur
	}
	if hasNewer {
		cur := EncodeCursor(c.EnvironmentID, q, Newer, newest)
		page.NewerCursor = &cur
	}
	return nil
}

// readOlderPage is the events of the range newest first, up to limit; more says the range holds older ones.
func readOlderPage(ctx context.Context, tx db.TenantTx, c Context, r pageRange, limit int32) ([]EventSummary, bool, error) {
	events, err := readOlder(ctx, tx, c, r, limit+1)
	if err != nil {
		return nil, false, err
	}
	more := len(events) > int(limit)
	return events[:min(len(events), int(limit))], more, nil
}

// readNewerPage is the events of the range nearest to its start, up to limit, in newest first order; more says the
// range holds newer ones.
func readNewerPage(ctx context.Context, tx db.TenantTx, c Context, r pageRange, limit int32) ([]EventSummary, bool, error) {
	events, err := readNewer(ctx, tx, c, r, limit+1)
	if err != nil {
		return nil, false, err
	}
	more := len(events) > int(limit)
	events = events[:min(len(events), int(limit))]
	slices.Reverse(events)
	return events, more, nil
}

// existsInRange is true when the range holds a readable event.
func existsInRange(ctx context.Context, tx db.TenantTx, c Context, r pageRange) (bool, error) {
	events, err := readNewer(ctx, tx, c, r, 1)
	return len(events) > 0, err
}

// GetEvent is the readable event with the seq: NotFound when it does not exist, is at or below the stored floor,
// was received before the retention start or belongs to a trace with a pending end-user erasure.
func (s *Service) GetEvent(ctx context.Context, tenantID, limitProjectID, environmentID string, seq int64) (Event, error) {
	return s.event(ctx, tenantID, limitProjectID, environmentID, func() (eventKey, error) { return eventKey{Seq: &seq}, nil })
}

// FindEvent is GetEvent for the event with the hash (hex, any case).
func (s *Service) FindEvent(ctx context.Context, tenantID, limitProjectID, environmentID, hash string) (Event, error) {
	return s.event(ctx, tenantID, limitProjectID, environmentID, func() (eventKey, error) {
		h, err := NormalizeHash(hash)
		return eventKey{Hash: &h}, err
	})
}

func (s *Service) event(ctx context.Context, tenantID, limitProjectID, environmentID string, keyOf func() (eventKey, error)) (Event, error) {
	var out Event
	err := s.readEnvironment(ctx, tenantID, limitProjectID, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, c Context) error {
		key, err := keyOf()
		if err != nil {
			return invalidRead(err)
		}
		floor, err := readFloor(ctx, tx, c)
		if err != nil {
			return err
		}
		var floorSeq int64
		if floor != nil {
			floorSeq = floor.Seq
		}
		found, err := readEvent(ctx, tx, c, key, floorSeq, env.ReceivedFrom())
		if err != nil {
			return err
		}
		if found == nil {
			return apierr.NewNotFound("Event not found")
		}
		out = *found
		return nil
	})
	return out, err
}

// Timeline is the count of events received in [from, to) in buckets of equal width, from the retention start. From is
// raised to the retention start when it is earlier; a window that ends at or before it has no buckets.
func (s *Service) Timeline(ctx context.Context, tenantID, limitProjectID, environmentID, fromText, toText string, buckets int) (Timeline, error) {
	var out Timeline
	err := s.readEnvironment(ctx, tenantID, limitProjectID, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, c Context) error {
		from, to, err := timelineWindow(fromText, toText, s.now())
		if err != nil {
			return invalidRead(err)
		}
		st, err := loadChainState(ctx, tx, c)
		if err != nil {
			return err
		}
		from = env.RaiseToFloor(from).Truncate(time.Millisecond)
		to = to.Truncate(time.Millisecond)
		out = Timeline{From: from, To: to, Buckets: []TimelineBucket{}, Head: st.head, Floor: st.floor, RetentionFrom: env.Floor}
		if !from.Before(to) {
			out.From = to
			return nil
		}
		bounds := BucketBounds(from, to, buckets)
		counts, err := readTimeline(ctx, tx, c, bounds, from, to, st.floorSeq)
		out.Buckets = TimelineBuckets(bounds, to, counts)
		return err
	})
	return out, err
}

// timelineWindow is the window of a timeline: a missing to is now, a missing from is to minus the default window.
func timelineWindow(fromText, toText string, now time.Time) (from, to time.Time, err error) {
	fromAt, err := parseOptionalTime("from", fromText)
	if err != nil {
		return from, to, err
	}
	toAt, err := parseOptionalTime("to", toText)
	if err != nil {
		return from, to, err
	}
	if toAt == nil {
		t := now.UTC().Truncate(time.Microsecond)
		toAt = &t
	}
	if fromAt == nil {
		t := toAt.Add(-trace.DefaultWindow)
		fromAt = &t
	}
	return *fromAt, *toAt, CheckWindow(fromAt, toAt)
}

// startAt is the range of a page that starts at seq at and goes to older events. An at before the readable part of
// the chain (at or below the stored floor, or received before the retention start) starts at the oldest readable
// event; an at above the head starts at the head.
func startAt(ctx context.Context, tx db.TenantTx, c Context, base pageRange, at int64) (Direction, pageRange, error) {
	r := base
	if at >= base.SeqFrom {
		if at < math.MaxInt64 {
			r.SeqTo = capBelow(r.SeqTo, at+1)
		}
		return Older, r, nil
	}
	oldest, err := readFirstReceivedFrom(ctx, tx, c, base.ReceivedFrom, base.SeqFrom, base.SeqTo)
	if err != nil {
		return "", r, err
	}
	if oldest != nil {
		r.SeqTo = capBelow(r.SeqTo, *oldest+1)
	}
	return Older, r, nil
}
