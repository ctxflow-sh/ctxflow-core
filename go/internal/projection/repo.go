package projection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// childBatch is the rows per insert of a child table.
const childBatch = 1000

// eventRecord is a ledger event as the projection reads it.
type eventRecord struct {
	Seq        int64
	Kind       string
	ReceivedAt time.Time
	TraceID    *string
	RedactedAt *time.Time
	Payload    []byte
}

// writtenSpan is a `span` row that was written: its id and the seq of its event.
type writtenSpan struct {
	ID  int64
	Seq int64
}

// cursorState is where the span projection of a chain stands against its ledger.
type cursorState struct {
	// LastSeq is the seq up to which every event has a `span` row (0: none, or no cursor).
	LastSeq int64
	// HeadSeq is the seq of the ledger head (0: empty chain).
	HeadSeq int64
	// ProjectionTag is the tag of the code the rows are written with (nil: not known).
	ProjectionTag *string
	// RebuildSeq is the seq the running re-projection has reached (nil: none is running).
	RebuildSeq *int64
}

// loadStoredContent is the payloads of the newest stored copy of each content hash of a kind, by hash.
func loadStoredContent(ctx context.Context, tx db.TenantTx, c chain, kind string, hashes []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if len(hashes) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).StoredContent(ctx, StoredContentParams{
		Hashes: hashes, TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Kind: kind,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: read stored %s: %w", kind, err)
	}
	for _, r := range rows {
		out[r.Hash] = r.Payload
	}
	return out, nil
}

// loadErasedTraces is the traces among traceIDs that a pending end-user erasure keeps hidden.
func loadErasedTraces(ctx context.Context, tx db.TenantTx, c chain, traceIDs []string) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	rows, err := New(db.Q(tx)).ErasedTraces(ctx, ErasedTracesParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: read erased traces: %w", err)
	}
	for _, id := range rows {
		out[id] = struct{}{}
	}
	return out, nil
}

// loadEventsBySeq reads the ledger events of the given seqs, in slices.
func loadEventsBySeq(ctx context.Context, tx db.TenantTx, c chain, seqs []int64) ([]eventRecord, error) {
	var out []eventRecord
	for start := 0; start < len(seqs); start += childBatch {
		rows, err := New(db.Q(tx)).EventsBySeq(ctx, EventsBySeqParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID,
			Seqs: seqs[start:min(start+childBatch, len(seqs))],
		})
		if err != nil {
			return nil, fmt.Errorf("projection: read events: %w", err)
		}
		for _, r := range rows {
			out = append(out, eventRecord(r))
		}
	}
	return out, nil
}

// loadEventsByTraces reads the span events of the given traces.
func loadEventsByTraces(ctx context.Context, tx db.TenantTx, c chain, traceIDs []string) ([]eventRecord, error) {
	rows, err := New(db.Q(tx)).EventsByTraces(ctx, EventsByTracesParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: read events of traces: %w", err)
	}
	out := make([]eventRecord, len(rows))
	for i, r := range rows {
		out[i] = eventRecord(r)
	}
	return out, nil
}

// loadEventsAfter reads the next ledger events after a seq, in seq order.
func loadEventsAfter(ctx context.Context, tx db.TenantTx, c chain, after int64, size int64) ([]eventRecord, error) {
	rows, err := New(db.Q(tx)).EventsAfter(ctx, EventsAfterParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, After: after, MaxRows: size,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: read events: %w", err)
	}
	out := make([]eventRecord, len(rows))
	for i, r := range rows {
		out[i] = eventRecord(r)
	}
	return out, nil
}

// writeSpans writes the `span` rows of a batch, one per event (per seq). A row that exists is refreshed in every
// column but its identity.
func writeSpans(ctx context.Context, tx db.TenantTx, c chain, batch []projected) ([]writtenSpan, error) {
	rows := make([]spanRow, len(batch))
	for i := range batch {
		rows[i] = batch[i].row
	}
	text, err := json.Marshal(rows)
	if err != nil {
		return nil, fmt.Errorf("projection: encode spans: %w", err)
	}
	written, err := New(db.Q(tx)).UpsertSpans(ctx, UpsertSpansParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Rows: text,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: write spans: %w", err)
	}
	out := make([]writtenSpan, len(written))
	for i, w := range written {
		out[i] = writtenSpan(w)
	}
	return out, nil
}

// assignSpanIDs gives each child row the id of its span row.
func assignSpanIDs(batch []projected, written []writtenSpan) {
	bySeq := make(map[int64]*projected, len(batch))
	for i := range batch {
		bySeq[batch[i].row.Seq] = &batch[i]
	}
	for _, w := range written {
		if p := bySeq[w.Seq]; p != nil {
			p.setSpanID(w.ID)
		}
	}
}

// setSpanID gives every child row of the span the id of its row.
func (p *projected) setSpanID(id int64) {
	setIDs(p.documents, id, func(r *documentRow, id int64) { r.SpanID = id })
	setIDs(p.artifactRefs, id, func(r *artifactRefRow, id int64) { r.SpanID = id })
	setIDs(p.artifactPairs, id, func(r *artifactPairRow, id int64) { r.SpanID = id })
	setIDs(p.chunks, id, func(r *chunkRow, id int64) { r.SpanID = id })
	setIDs(p.links, id, func(r *linkRow, id int64) { r.SpanID = id })
	setIDs(p.events, id, func(r *eventRow, id int64) { r.SpanID = id })
}

func setIDs[T any](rows []T, id int64, set func(*T, int64)) {
	for i := range rows {
		set(&rows[i], id)
	}
}

// collect is the rows of one child table of the batch, in the order of the batch.
func collect[T any](batch []projected, pick func(*projected) []T) []T {
	var out []T
	for i := range batch {
		out = append(out, pick(&batch[i])...)
	}
	return out
}

// insertChildren inserts the rows of one child table in slices, with insert taking the JSON array of a slice.
func insertChildren[T any](rows []T, insert func(text []byte) error) error {
	for start := 0; start < len(rows); start += childBatch {
		text, err := json.Marshal(rows[start:min(start+childBatch, len(rows))])
		if err != nil {
			return fmt.Errorf("projection: encode child rows: %w", err)
		}
		if err := insert(text); err != nil {
			return err
		}
	}
	return nil
}

// replaceLists replaces the child rows (documents, artifacts, pairs, chunks, links, events) of the span rows that were
// written.
func replaceLists(ctx context.Context, tx db.TenantTx, c chain, batch []projected, written []writtenSpan) error {
	if len(written) == 0 {
		return nil
	}
	assignSpanIDs(batch, written)
	ids := make([]int64, len(written))
	for i, w := range written {
		ids[i] = w.ID
	}
	q := New(db.Q(tx))
	for _, del := range []func(context.Context, []int64) error{
		q.DeleteSpanDocuments, q.DeleteSpanArtifactRefs, q.DeleteSpanArtifactPairs, q.DeleteSpanChunks,
		q.DeleteSpanLinks, q.DeleteSpanEvents,
	} {
		if err := del(ctx, ids); err != nil {
			return fmt.Errorf("projection: delete child rows: %w", err)
		}
	}
	t, p, e := c.TenantID, c.ProjectID, c.EnvironmentID
	steps := []error{
		insertChildren(collect(batch, func(x *projected) []documentRow { return x.documents }), func(rows []byte) error {
			return q.InsertSpanDocuments(ctx, InsertSpanDocumentsParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
		insertChildren(collect(batch, func(x *projected) []artifactRefRow { return x.artifactRefs }), func(rows []byte) error {
			return q.InsertSpanArtifactRefs(ctx, InsertSpanArtifactRefsParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
		insertChildren(collect(batch, func(x *projected) []artifactPairRow { return x.artifactPairs }), func(rows []byte) error {
			return q.InsertSpanArtifactPairs(ctx, InsertSpanArtifactPairsParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
		insertChildren(collect(batch, func(x *projected) []chunkRow { return x.chunks }), func(rows []byte) error {
			return q.InsertSpanChunks(ctx, InsertSpanChunksParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
		insertChildren(collect(batch, func(x *projected) []linkRow { return x.links }), func(rows []byte) error {
			return q.InsertSpanLinks(ctx, InsertSpanLinksParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
		insertChildren(collect(batch, func(x *projected) []eventRow { return x.events }), func(rows []byte) error {
			return q.InsertSpanEvents(ctx, InsertSpanEventsParams{TenantID: t, ProjectID: p, EnvironmentID: e, Rows: rows})
		}),
	}
	if err := errors.Join(steps...); err != nil {
		return fmt.Errorf("projection: insert child rows: %w", err)
	}
	return nil
}

// createCursor creates the cursor of a chain when missing.
func createCursor(ctx context.Context, tx db.TenantTx, c chain, lastSeq int64, tag *string) error {
	err := New(db.Q(tx)).InsertCursor(ctx, InsertCursorParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, LastSeq: lastSeq, ProjectionTag: tag,
	})
	if err != nil {
		return fmt.Errorf("projection: create cursor: %w", err)
	}
	return nil
}

// moveCursor moves last_seq from the old head to the new one (compare-and-set) and drops the tag of a chain marked
// with another one.
func moveCursor(ctx context.Context, tx db.TenantTx, c chain, previousHead, head int64, tag string) error {
	err := New(db.Q(tx)).AdvanceCursor(ctx, AdvanceCursorParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID,
		PreviousHead: previousHead, Head: head, ProjectionTag: tag,
	})
	if err != nil {
		return fmt.Errorf("projection: move cursor: %w", err)
	}
	return nil
}

// loadState reads the cursor and the ledger head of a chain, in one statement. A chain with no head reads as empty.
func loadState(ctx context.Context, tx db.TenantTx, c chain) (cursorState, error) {
	row, err := New(db.Q(tx)).RebuildState(ctx, RebuildStateParams(c))
	if errors.Is(err, db.ErrNoRows) {
		return cursorState{}, nil
	}
	if err != nil {
		return cursorState{}, fmt.Errorf("projection: read state: %w", err)
	}
	state := cursorState{HeadSeq: row.HeadSeq, ProjectionTag: row.ProjectionTag, RebuildSeq: row.RebuildSeq}
	if row.LastSeq != nil {
		state.LastSeq = *row.LastSeq
	}
	return state, nil
}

// loadCursorLocked reads the tag and the rebuild position of the cursor of a chain under a row lock; found is false when
// the chain has no cursor.
func loadCursorLocked(ctx context.Context, tx db.TenantTx, c chain) (tag *string, rebuildSeq *int64, found bool, err error) {
	row, err := New(db.Q(tx)).LockCursor(ctx, LockCursorParams(c))
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("projection: lock cursor: %w", err)
	}
	return row.ProjectionTag, row.RebuildSeq, true, nil
}

// startWalk starts the re-projection of a chain with the code tag: rebuild_seq goes to 0 and the tag to tag.
func startWalk(ctx context.Context, tx db.TenantTx, c chain, tag string) error {
	err := New(db.Q(tx)).StartRebuildWalk(ctx, StartRebuildWalkParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, ProjectionTag: tag,
	})
	if err != nil {
		return fmt.Errorf("projection: start walk: %w", err)
	}
	return nil
}

// setProjected records that the chain is written whole by the code tag.
func setProjected(ctx context.Context, tx db.TenantTx, c chain, tag string) error {
	err := New(db.Q(tx)).MarkProjected(ctx, MarkProjectedParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, ProjectionTag: tag,
	})
	if err != nil {
		return fmt.Errorf("projection: mark projected: %w", err)
	}
	return nil
}

// loadCursor reads the cursor of a chain (with a row lock when lock is set); found is false when it has none.
func loadCursor(ctx context.Context, tx db.TenantTx, c chain, lock bool) (cur cursorState, found bool, err error) {
	q := New(db.Q(tx))
	if lock {
		row, err := q.LockRebuildCursor(ctx, LockRebuildCursorParams(c))
		if errors.Is(err, db.ErrNoRows) {
			return cursorState{}, false, nil
		}
		if err != nil {
			return cursorState{}, false, fmt.Errorf("projection: lock cursor: %w", err)
		}
		return cursorState{LastSeq: row.LastSeq, RebuildSeq: row.RebuildSeq, ProjectionTag: row.ProjectionTag}, true, nil
	}
	row, err := q.ReadCursor(ctx, ReadCursorParams(c))
	if errors.Is(err, db.ErrNoRows) {
		return cursorState{}, false, nil
	}
	if err != nil {
		return cursorState{}, false, fmt.Errorf("projection: read cursor: %w", err)
	}
	return cursorState{LastSeq: row.LastSeq, RebuildSeq: row.RebuildSeq, ProjectionTag: row.ProjectionTag}, true, nil
}

// lockChain locks the ledger head of a chain until the transaction ends, as an append does.
func lockChain(ctx context.Context, tx db.TenantTx, c chain) error {
	if _, err := New(db.Q(tx)).LockChainHead(ctx, LockChainHeadParams(c)); err != nil && !errors.Is(err, db.ErrNoRows) {
		return fmt.Errorf("projection: lock head: %w", err)
	}
	return nil
}

// casLastSeq moves last_seq from one value to another (compare-and-set); false when the cursor was not at from.
func casLastSeq(ctx context.Context, tx db.TenantTx, c chain, from, to int64) (bool, error) {
	n, err := New(db.Q(tx)).MoveLastSeq(ctx, MoveLastSeqParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, FromSeq: from, ToSeq: to,
	})
	if err != nil {
		return false, fmt.Errorf("projection: move last_seq: %w", err)
	}
	return n > 0, nil
}

// casRebuildSeq moves rebuild_seq from one value to another for the walk of the same tag (compare-and-set); a nil to
// ends the walk. False when the walk is not at from, or is not of this tag.
func casRebuildSeq(ctx context.Context, tx db.TenantTx, c chain, from int64, to *int64, tag string) (bool, error) {
	n, err := New(db.Q(tx)).MoveRebuildSeq(ctx, MoveRebuildSeqParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, FromSeq: &from, ToSeq: to, ProjectionTag: tag,
	})
	if err != nil {
		return false, fmt.Errorf("projection: move rebuild_seq: %w", err)
	}
	return n > 0, nil
}

// listChains lists the chains the rebuild covers, through the SECURITY DEFINER function, outside any chain.
func listChains(ctx context.Context, u db.Unscoped, tag string, all bool, project, environment *string, limit int32) ([]chain, error) {
	rows, err := New(db.Q(u)).RebuildChains(ctx, RebuildChainsParams{
		ProjectionTag: tag, AllChains: all, ProjectID: project, EnvironmentID: environment, MaxChains: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("projection: list chains: %w", err)
	}
	out := make([]chain, len(rows))
	for i, r := range rows {
		out[i] = chain(r)
	}
	return out, nil
}
