package projection

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The calls of the rebuild against the database: one transaction per call, each with row-level security set to the
// chain and a statement timeout of batchTimeout. The reference is `openRebuildSession` of server/trace/trace.repo.ts.

// batchTimeout is the statement timeout of one batch transaction.
const batchTimeout = 60 * time.Second

// walkEnd is how a walk ends for this process.
type walkEnd string

const (
	// walkDone: the walk moved the cursor to the end.
	walkDone walkEnd = "done"
	// walkLost: another run with the same tag moved or cleared the cursor; that run owns the chain.
	walkLost walkEnd = "lost"
	// walkReset: the tag of the cursor is not ours any more: the projection of the chain was invalidated, for example
	// by an append of another version, and the chain needs a new start.
	walkReset walkEnd = "reset"
)

// batchResult is what one batch of a rebuild did.
type batchResult struct {
	// events is the ledger events read (every kind).
	events int
	// spans is the `span` rows written (one per live span event).
	spans int
	// lastSeq is the seq of the last event read; the cursor now stands here.
	lastSeq int64
}

// cursorWhich is the cursor a rebuild walks: last_seq (catch up a chain that is behind) or rebuild_seq (project it all
// again).
type cursorWhich string

const (
	whichLastSeq    cursorWhich = "last_seq"
	whichRebuildSeq cursorWhich = "rebuild_seq"
)

// seenState is the part of the cursor that startRebuild compares with: what the plan of a chain saw.
type seenState struct {
	ProjectionTag *string
	RebuildSeq    *int64
}

// inChain runs fn in a transaction where row-level security is set to the chain.
func (s *Service) inChain(ctx context.Context, c chain, fn func(context.Context, db.TenantTx) error) error {
	return db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: c.ProjectID}, func(ctx context.Context, tx db.TenantTx) error {
		if err := tx.SetLocal(ctx, db.StatementTimeout(batchTimeout)); err != nil {
			return fmt.Errorf("projection: %w", err)
		}
		return fn(ctx, tx)
	})
}

// listChains lists the chains the rebuild covers, outside any chain transaction.
func (s *Service) listChains(ctx context.Context, tag string, all bool, project, environment *string, limit int32) ([]chain, error) {
	var chains []chain
	err := db.WithoutTenant(ctx, s.pool, false, func(ctx context.Context, u db.Unscoped) (err error) {
		chains, err = listChains(ctx, u, tag, all, project, environment, limit)
		return err
	})
	return chains, err
}

// state reads where the span projection of a chain stands against its ledger.
func (s *Service) state(ctx context.Context, c chain) (cursorState, error) {
	var state cursorState
	err := s.inChain(ctx, c, func(ctx context.Context, tx db.TenantTx) (err error) {
		state, err = loadState(ctx, tx, c)
		return err
	})
	return state, err
}

// ensureCursor creates the cursor row when missing, in a transaction of its own before a walk (lock order).
func (s *Service) ensureCursor(ctx context.Context, c chain) error {
	return s.inChain(ctx, c, func(ctx context.Context, tx db.TenantTx) error { return createCursor(ctx, tx, c, 0, nil) })
}

// markProjected records that the chain is written whole by the code tag (a catch-up that begins at the first event
// does that, even if it is interrupted: the chain stays behind its head until it ends), so no separate re-projection
// is left to do.
func (s *Service) markProjected(ctx context.Context, c chain, tag string) error {
	return s.inChain(ctx, c, func(ctx context.Context, tx db.TenantTx) error {
		if err := createCursor(ctx, tx, c, 0, nil); err != nil {
			return err
		}
		return setProjected(ctx, tx, c, tag)
	})
}

// startRebuild starts the re-projection of a chain with the code tag: rebuild_seq goes to 0 and projection_tag to tag.
// A walk that is already running for the same tag is left as it is (it resumes); one for another tag starts again.
// last_seq is never touched, and the `span` rows stay (and are served) until a batch writes them again.
//
// With seen (the state the caller planned from) the decision is made on the locked cursor row: a row whose tag is not
// tag (or is null) was invalidated, so the chain starts; a row with tag that is not as seen says another run has
// started or finished it, so it is left alone and the result is false (a run that read the state before another run
// finished the chain cannot start it from zero again). Without seen (an explicit --all) it forces the start and
// returns true.
func (s *Service) startRebuild(ctx context.Context, c chain, tag string, seen *seenState) (bool, error) {
	var started bool
	err := s.inChain(ctx, c, func(ctx context.Context, tx db.TenantTx) error {
		if err := createCursor(ctx, tx, c, 0, nil); err != nil {
			return err
		}
		rowTag, rebuildSeq, _, err := loadCursorLocked(ctx, tx, c)
		if err != nil {
			return err
		}
		sameTag := rowTag != nil && *rowTag == tag
		running := sameTag && rebuildSeq != nil
		// A walk of this code is running: resume it, writing nothing (a planned start only if that is the walk the plan
		// saw).
		if seen == nil && running {
			started = true
			return nil
		}
		if seen != nil && sameTag {
			started = running && seen.ProjectionTag != nil && *seen.ProjectionTag == tag && seen.RebuildSeq != nil
			return nil
		}
		started = true
		return startWalk(ctx, tx, c, tag)
	})
	return started, err
}

// batch projects the next size ledger events after the cursor which in one transaction: it reads the ledger by (chain,
// seq), moves the cursor with a compare-and-set, then writes only the rows of those events. The last batch of a
// last_seq walk locks the chain head first, so last_seq ends at the head even when an append commits meanwhile. A
// rebuild_seq batch reads the cursor row with a row lock, so its decision comes from the row it then moves: another
// tag is reset, a cleared cursor with our tag is lost, and a walk of other code cannot move it. It returns the end of
// the walk for this process (batchResult.end) instead of a batch.
func (s *Service) batch(ctx context.Context, c chain, size int, which cursorWhich, tag string) (batchResult, walkEnd, error) {
	var result batchResult
	var end walkEnd
	err := s.inChain(ctx, c, func(ctx context.Context, tx db.TenantTx) (err error) {
		result, end, err = rebuildBatch(ctx, tx, c, size, which, tag)
		return err
	})
	return result, end, err
}

// position is where a batch starts: the seq it reads after, or the end of the walk for this process.
func position(ctx context.Context, tx db.TenantTx, c chain, which cursorWhich, tag string) (from int64, end walkEnd, err error) {
	cursor, found, err := loadCursor(ctx, tx, c, which == whichRebuildSeq)
	switch {
	case err != nil:
		return 0, "", err
	case !found:
		return 0, walkLost, nil
	case which == whichLastSeq:
		return cursor.LastSeq, "", nil
	case cursor.ProjectionTag == nil || *cursor.ProjectionTag != tag:
		return 0, walkReset, nil
	case cursor.RebuildSeq == nil:
		return 0, walkLost, nil
	}
	return *cursor.RebuildSeq, "", nil
}

// readNext reads the next events after from. The last batch of a last_seq walk locks the chain head and reads again:
// an append that committed after the first read moved the head but not last_seq (the hook only moves it from the old
// head), and no append can commit until this batch ends.
func readNext(ctx context.Context, tx db.TenantTx, c chain, from int64, size int, which cursorWhich) ([]eventRecord, error) {
	events, err := loadEventsAfter(ctx, tx, c, from, int64(size))
	if err != nil || which != whichLastSeq || len(events) >= size {
		return events, err
	}
	if err := lockChain(ctx, tx, c); err != nil {
		return nil, err
	}
	return loadEventsAfter(ctx, tx, c, from, int64(size))
}

// moveCursorTo moves the cursor of the walk from the position to the last event read (or ends the walk); false when
// another run moved it.
func moveCursorTo(ctx context.Context, tx db.TenantTx, c chain, which cursorWhich, tag string, from int64, events []eventRecord) (bool, error) {
	var last *int64
	if len(events) > 0 {
		last = &events[len(events)-1].Seq
	}
	if which == whichLastSeq {
		return casLastSeq(ctx, tx, c, from, *last)
	}
	return casRebuildSeq(ctx, tx, c, from, last, tag)
}

func rebuildBatch(ctx context.Context, tx db.TenantTx, c chain, size int, which cursorWhich, tag string) (batchResult, walkEnd, error) {
	from, end, err := position(ctx, tx, c, which, tag)
	if err != nil || end != "" {
		return batchResult{}, end, err
	}
	events, err := readNext(ctx, tx, c, from, size, which)
	if err != nil {
		return batchResult{}, "", err
	}
	if len(events) == 0 && which == whichLastSeq {
		return batchResult{}, walkDone, nil
	}
	moved, err := moveCursorTo(ctx, tx, c, which, tag, from, events)
	switch {
	case err != nil:
		return batchResult{}, "", err
	case !moved:
		return batchResult{}, walkLost, nil
	case len(events) == 0:
		return batchResult{}, walkDone, nil
	}
	spans, err := projectEvents(ctx, tx, c, events)
	if err != nil {
		return batchResult{}, "", err
	}
	return batchResult{events: len(events), spans: spans, lastSeq: events[len(events)-1].Seq}, "", nil
}
