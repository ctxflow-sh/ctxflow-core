package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// neverNeeds are the signals the never retrieved view needs: retrieval ids (what was retrieved, by id) and index writes (what the index holds).
var neverNeeds = []Signal{SignalRetrievalIDs, SignalIndexWrites}

// neverRead is a page of the list, the totals of the whole range and the guard counts, from one evaluation.
type neverRead struct {
	page   NeverRetrievedPage
	counts neverCounts
}

// NeverRetrieved is the live chunks of the index that no agent retrieved in the range, by document or by chunk,
// keyset-paged. The figure is unavailable without retrieval ids or index writes, with no live chunk, or when the retrieved ids do not
// match the chunk ids of the index; partial when either the match rate or the retrieval ids coverage is below 100 %.
func (s *Service) NeverRetrieved(ctx context.Context, c tenant.Context, environmentID string, r Range, level string, p Page) (out NeverRetrieved, err error) {
	after, err := neverAfter(level, p.Cursor)
	if err != nil {
		return out, err
	}
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) (err error) {
		out, err = neverRetrievedIn(ctx, tx, env, present, r, level, after, p.Limit)
		return err
	})
	return out, err
}

// neverRetrievedIn is NeverRetrieved over the snapshot of tx.
func neverRetrievedIn(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool, r Range, level string, after *neverCursor, limit int) (NeverRetrieved, error) {
	out := NeverRetrieved{EnvironmentID: env.EnvironmentID, Range: windowRange(&r.From, &r.To, r.Defaulted)}
	if m := missing(neverNeeds, present); len(m) > 0 {
		out.Result = unavailable[NeverRetrievedContent](missingSignalsReason(m), new(missingSignalsUnlockedBy(m)), firstGuidePath(m))
		return out, nil
	}
	// The history is sorted once per request: keep it in memory (transaction-local).
	if err := tx.SetLocal(ctx, db.JIT(false), db.WorkMem(64)); err != nil {
		return out, err
	}
	var read neverRead
	var err error
	if level == "documents" {
		read, err = readNeverDocuments(ctx, tx, env, r, after, limit)
	} else {
		read, err = readNeverChunks(ctx, tx, env, r, after, limit)
	}
	if err != nil {
		return out, err
	}
	out.Result, err = neverFigure(ctx, tx, env, read)
	return out, err
}

// neverAfter decodes the cursor of the level: nil without a cursor, an invalid-cursor error on anything else.
func neverAfter(level, cursor string) (*neverCursor, error) {
	if cursor == "" {
		return nil, nil
	}
	parts := decodeCursor(cursor)
	if level == "documents" {
		never, ok := firstSafeInt(parts)
		key, keyOK := secondKey(parts)
		if !ok || !keyOK {
			return nil, invalidCursor()
		}
		return &neverCursor{Never: int(never), Key: key}, nil
	}
	since, ok := firstCursorTime(parts)
	key, keyOK := secondKey(parts)
	if !ok || !keyOK {
		return nil, invalidCursor()
	}
	return &neverCursor{Since: since, Key: key}, nil
}

// neverFigure is the figure of the view for what was read: the guard against a false 0 and the retrieval ids coverage.
func neverFigure(ctx context.Context, tx db.TenantTx, env db.Environment, read neverRead) (Figure[NeverRetrievedContent], error) {
	counts := read.counts
	if counts.Total == 0 {
		return unavailable[NeverRetrievedContent](noLiveChunks, nil, nil), nil
	}
	if counts.Retrieved > 0 && counts.Matched == 0 {
		return unavailable[NeverRetrievedContent](zeroMatch, new(zeroMatchUnlock), signalGuidePath(SignalRetrievalIDs)), nil
	}
	num, den, err := loadRetrievalIDCoverage(ctx, tx, env)
	if err != nil {
		return Figure[NeverRetrievedContent]{}, err
	}
	matchRate, idCoverage := ratioOrNull(counts.Matched, counts.Retrieved), ratioOrNull(num, den)
	guard := MatchGuard{MatchRate: matchRate, RetrievalIDCoverage: idCoverage, Complete: fullRatio(matchRate) && fullRatio(idCoverage)}
	content := NeverRetrievedContent{Guard: guard, Total: ratioOf(counts.NeverTotal, counts.Total), Page: read.page}
	if guard.Complete {
		return available(content), nil
	}
	return partial(content, neverPartialReason, &retrievalIDsUnlock, signalGuidePath(SignalRetrievalIDs)), nil
}

// neverRow is a row of the view as the paging reads it.
type neverRow interface {
	rowKey() *string
	rowSource() *string
	rowCounts() neverCounts
	rowPosition() any
}

func (d neverDocument) rowKey() *string        { return d.Key }
func (d neverDocument) rowSource() *string     { return d.SourceID }
func (d neverDocument) rowCounts() neverCounts { return d.neverCounts }
func (d neverDocument) rowPosition() any       { return d.Never }

func (c neverChunk) rowKey() *string        { return c.Key }
func (c neverChunk) rowSource() *string     { return c.SourceID }
func (c neverChunk) rowCounts() neverCounts { return c.neverCounts }
func (c neverChunk) rowPosition() any       { return c.SinceText }

// readNeverLevel is a page of rows of one level: the rows with a key, their source titles and the next cursor.
// `fill` puts the rows of the page, shown, into the page.
func readNeverLevel[T neverRow](ctx context.Context, tx db.TenantTx, env db.Environment, level string, rows []T, limit int, fill func(*NeverRetrievedPage, []T, map[string]string)) (neverRead, error) {
	var found []T
	for _, row := range rows {
		if row.rowKey() != nil {
			found = append(found, row)
		}
	}
	page := found[:min(len(found), limit)]
	ids := []string{}
	for _, row := range page {
		if id := row.rowSource(); id != nil {
			ids = append(ids, *id)
		}
	}
	titles, err := loadSourceTitles(ctx, tx, env, ids)
	if err != nil {
		return neverRead{}, err
	}
	res := neverRead{page: NeverRetrievedPage{Level: level}, counts: firstCounts(rows, T.rowCounts)}
	fill(&res.page, page, titles)
	if len(found) > limit {
		last := page[len(page)-1]
		res.page.NextCursor = new(encodeCursor(last.rowPosition(), *last.rowKey()))
	}
	return res, nil
}

// readNeverDocuments is a page of documents with live chunks nobody retrieved, most such chunks first.
func readNeverDocuments(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, limit int) (neverRead, error) {
	rows, err := loadNeverDocuments(ctx, tx, env, r.From, r.To, after, limit+1)
	if err != nil {
		return neverRead{}, err
	}
	return readNeverLevel(ctx, tx, env, "documents", rows, limit, func(p *NeverRetrievedPage, page []neverDocument, t map[string]string) {
		p.Documents = slicesx.Map(page, func(d neverDocument) NeverDocumentRow { return neverDocumentRow(d, t) })
	})
}

// readNeverChunks is a page of the live chunks nobody retrieved, the longest in the index first.
func readNeverChunks(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, limit int) (neverRead, error) {
	rows, err := loadNeverChunks(ctx, tx, env, r.From, r.To, after, limit+1)
	if err != nil {
		return neverRead{}, err
	}
	return readNeverLevel(ctx, tx, env, "chunks", rows, limit, func(p *NeverRetrievedPage, page []neverChunk, t map[string]string) {
		p.Chunks = slicesx.Map(page, func(c neverChunk) NeverChunkRow { return neverChunkRow(c, t) })
	})
}
