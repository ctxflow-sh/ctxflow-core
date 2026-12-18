package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// neverNeeds are the signals the never retrieved view needs: S4 (what was retrieved, by id) and S9 (what the index holds).
var neverNeeds = []Signal{S4, S9}

// neverRead is a page of the list, the totals of the whole range and the guard counts, from one evaluation.
type neverRead struct {
	page   NeverRetrievedPage
	counts neverCounts
}

// NeverRetrieved is the live chunks of the index that no agent retrieved in the range, by document or by chunk,
// keyset-paged. The figure is unavailable without S4 or S9, with no live chunk, or when the retrieved ids do not
// match the chunk ids of the index; partial when either the match rate or the S4 coverage is below 100 %.
func (s *Service) NeverRetrieved(ctx context.Context, c tenant.Context, environmentID string, r Range, level string, p Page) (out NeverRetrieved, err error) {
	after, err := neverAfter(level, p.Cursor)
	if err != nil {
		return out, err
	}
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out = NeverRetrieved{EnvironmentID: env.EnvironmentID, Range: appliedRange(&r.From, &r.To, false, "")}
		present, err := loadSignals(ctx, tx, env)
		if err != nil {
			return err
		}
		if m := missing(neverNeeds, present); len(m) > 0 {
			out.Result = unavailable[NeverRetrievedContent](missingSignalsReason(m), strp(missingSignalsUnlockedBy(m)), firstGuidePath(m))
			return nil
		}
		// The history is sorted once per request: keep it in memory (transaction-local).
		if err := tx.SetLocal(ctx, db.JIT(false), db.WorkMem(64)); err != nil {
			return err
		}
		var read neverRead
		if level == "documents" {
			read, err = readNeverDocuments(ctx, tx, env, r, after, p.Limit)
		} else {
			read, err = readNeverChunks(ctx, tx, env, r, after, p.Limit)
		}
		if err != nil {
			return err
		}
		out.Result, err = neverFigure(ctx, tx, env, read)
		return err
	})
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

// neverFigure is the figure of the view for what was read: the guard against a false 0 and the S4 coverage.
func neverFigure(ctx context.Context, tx db.TenantTx, env db.Environment, read neverRead) (Figure[NeverRetrievedContent], error) {
	counts := read.counts
	if counts.Total == 0 {
		return unavailable[NeverRetrievedContent](noLiveChunks, nil, nil), nil
	}
	if counts.Retrieved > 0 && counts.Matched == 0 {
		return unavailable[NeverRetrievedContent](zeroMatch, strp(zeroMatchUnlock), signalGuidePath(S4)), nil
	}
	num, den, err := loadS4Coverage(ctx, tx, env)
	if err != nil {
		return Figure[NeverRetrievedContent]{}, err
	}
	matchRate, s4 := ratioOrNull(counts.Matched, counts.Retrieved), ratioOrNull(num, den)
	guard := MatchGuard{Complete: fullRatio(matchRate) && fullRatio(s4)}
	if matchRate != nil {
		guard.MatchRate = api.Some(*matchRate)
	}
	if s4 != nil {
		guard.S4Coverage = api.Some(*s4)
	}
	content := NeverRetrievedContent{Guard: guard, Total: ratioOf(counts.NeverTotal, counts.Total), Page: read.page}
	if guard.Complete {
		return available(content), nil
	}
	return partial(content, neverPartialReason, &s4Unlock, signalGuidePath(S4)), nil
}

// neverLevel is what differs between the two levels of the view: how a row is read and shown and its keyset position.
type neverLevel[T any] struct {
	name     string
	load     func(context.Context, db.TenantTx, db.Environment, Range, *neverCursor, int) ([]T, error)
	key      func(T) *string
	sourceID func(T) *string
	counts   func(T) neverCounts
	items    func([]T, map[string]string) NeverItems
	position func(T) any
}

// readNeverLevel is a page of rows of one level: the rows with a key, their source titles and the next cursor.
func readNeverLevel[T any](ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, limit int, lv neverLevel[T]) (neverRead, error) {
	rows, err := lv.load(ctx, tx, env, r, after, limit+1)
	if err != nil {
		return neverRead{}, err
	}
	var found []T
	for _, row := range rows {
		if lv.key(row) != nil {
			found = append(found, row)
		}
	}
	page := found[:min(len(found), limit)]
	ids := []string{}
	for _, row := range page {
		if id := lv.sourceID(row); id != nil {
			ids = append(ids, *id)
		}
	}
	titles, err := loadSourceTitles(ctx, tx, env, ids)
	if err != nil {
		return neverRead{}, err
	}
	res := neverRead{page: NeverRetrievedPage{Level: lv.name, Items: lv.items(page, titles)}, counts: firstCounts(rows, lv.counts)}
	if len(found) > limit {
		last := page[len(page)-1]
		res.page.NextCursor = strp(encodeCursor(lv.position(last), *lv.key(last)))
	}
	return res, nil
}

var documentsLevel = neverLevel[neverDocument]{
	name: "documents",
	load: func(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, n int) ([]neverDocument, error) {
		return loadNeverDocuments(ctx, tx, env, r.From, r.To, after, n)
	},
	key: func(d neverDocument) *string { return d.Key }, sourceID: func(d neverDocument) *string { return d.SourceID },
	counts: func(d neverDocument) neverCounts { return d.neverCounts },
	items: func(page []neverDocument, t map[string]string) NeverItems {
		rows := make([]NeverDocumentRow, len(page))
		for i, d := range page {
			rows[i] = neverDocumentRow(d, t)
		}
		return NeverItems{Documents: rows}
	},
	position: func(d neverDocument) any { return d.Never },
}

var chunksLevel = neverLevel[neverChunk]{
	name: "chunks",
	load: func(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, n int) ([]neverChunk, error) {
		return loadNeverChunks(ctx, tx, env, r.From, r.To, after, n)
	},
	key: func(c neverChunk) *string { return c.Key }, sourceID: func(c neverChunk) *string { return c.SourceID },
	counts: func(c neverChunk) neverCounts { return c.neverCounts },
	items: func(page []neverChunk, t map[string]string) NeverItems {
		rows := make([]NeverChunkRow, len(page))
		for i, c := range page {
			rows[i] = neverChunkRow(c, t)
		}
		return NeverItems{Chunks: rows, chunks: true}
	},
	position: func(c neverChunk) any { return c.SinceText },
}

// readNeverDocuments is a page of documents with live chunks nobody retrieved, most such chunks first.
func readNeverDocuments(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, limit int) (neverRead, error) {
	return readNeverLevel(ctx, tx, env, r, after, limit, documentsLevel)
}

// readNeverChunks is a page of the live chunks nobody retrieved, the longest in the index first.
func readNeverChunks(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, after *neverCursor, limit int) (neverRead, error) {
	return readNeverLevel(ctx, tx, env, r, after, limit, chunksLevel)
}
