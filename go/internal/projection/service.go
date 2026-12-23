package projection

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// spanBatch is the span rows per write.
const spanBatch = 200

// Service holds the use cases of the span projection: the append hook and the rebuild.
type Service struct {
	pool *db.Pool
	log  *slog.Logger
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, log: log}
}

func chainOf(c ledger.Context) chain {
	return chain{TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID}
}

// Hook is the append hook that projects the spans of an append, in its transaction: it creates or moves the cursor of
// the chain, then writes the `span` row of each new span event and its child rows. Locks are taken in this order:
// the chain head (the append holds it), the cursor row, the `span` rows.
func (s *Service) Hook(c ledger.Context) ledger.AppendHook {
	ch := chainOf(c)
	return func(ctx context.Context, tx db.TenantTx, spanSeqs []int64, info ledger.AppendInfo) error {
		// A chain that starts here is written whole by this code.
		var lastSeq int64
		var tag *string
		if info.PreviousHeadSeq == 0 {
			lastSeq, tag = info.HeadSeq, new(ProjectionTag)
		}
		if err := createCursor(ctx, tx, ch, lastSeq, tag); err != nil {
			return err
		}
		if err := moveCursor(ctx, tx, ch, info.PreviousHeadSeq, info.HeadSeq, ProjectionTag); err != nil {
			return err
		}
		if len(spanSeqs) == 0 {
			return nil
		}
		events, err := loadEventsBySeq(ctx, tx, ch, spanSeqs)
		if err != nil {
			return err
		}
		_, err = projectEvents(ctx, tx, ch, events)
		return err
	}
}

// projectEvents projects the span events: one `span` row per event (per seq), with its child rows. Every received span
// is kept (a duplicate has its own row; each reader picks the latest version inside its own query). The same event
// projected again (a rebuild, a change of the projection) overwrites its row and replaces its child rows. It returns
// the number of `span` rows written.
func projectEvents(ctx context.Context, tx db.TenantTx, c chain, events []eventRecord) (int, error) {
	live := liveSpans(events)
	if ids := traceIDsOf(live); len(ids) > 0 {
		erased, err := loadErasedTraces(ctx, tx, c, ids)
		if err != nil {
			return 0, err
		}
		live = withoutErased(live, erased)
	}
	if len(live) == 0 {
		return 0, nil
	}
	entries, err := buildEntries(ctx, tx, c, live)
	if err != nil {
		return 0, err
	}
	for start := 0; start < len(entries); start += spanBatch {
		batch := entries[start:min(start+spanBatch, len(entries))]
		written, err := writeSpans(ctx, tx, c, batch)
		if err != nil {
			return 0, err
		}
		if err := replaceLists(ctx, tx, c, batch, written); err != nil {
			return 0, fmt.Errorf("projection: %w", err)
		}
	}
	return len(entries), nil
}

// buildEntries unpacks the span events into the rows of the `span` tables, with the resources and scopes they name.
func buildEntries(ctx context.Context, tx db.TenantTx, c chain, live []eventRecord) ([]projected, error) {
	decoded, err := decodeEvents(live)
	if err != nil {
		return nil, err
	}
	resourceHashes, scopeHashes := hashesOf(decoded)
	resources, err := loadStoredContent(ctx, tx, c, "resource", resourceHashes)
	if err != nil {
		return nil, err
	}
	scopes, err := loadStoredContent(ctx, tx, c, "scope", scopeHashes)
	if err != nil {
		return nil, err
	}
	return buildProjected(c, decoded, resources, scopes)
}

// reprojectChunk is the traces per read of Reproject.
const reprojectChunk = 200

// Reproject projects the span events of the given traces again, in the transaction of the caller: it overwrites their
// `span` rows and replaces their child rows, and leaves out the traces of a pending end-user erasure. The erasure uses
// it to hide the traces it marks and to show them again when it is cancelled.
func (s *Service) Reproject(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs []string) error {
	ch := chainOf(c)
	for start := 0; start < len(traceIDs); start += reprojectChunk {
		events, err := loadEventsByTraces(ctx, tx, ch, traceIDs[start:min(start+reprojectChunk, len(traceIDs))])
		if err != nil {
			return err
		}
		if _, err := projectEvents(ctx, tx, ch, events); err != nil {
			return err
		}
	}
	return nil
}

// ConversationRefs returns the refs among wanted that a span of these traces has, read from the ledger and unpacked as
// Reproject does, without writing anything. It stops reading once it has found them all.
func (s *Service) ConversationRefs(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs, wanted []string) ([]string, error) {
	ch := chainOf(c)
	missing := make(map[string]bool, len(wanted))
	for _, ref := range wanted {
		missing[ref] = true
	}
	var found []string
	for start := 0; start < len(traceIDs) && len(missing) > 0; start += reprojectChunk {
		events, err := loadEventsByTraces(ctx, tx, ch, traceIDs[start:min(start+reprojectChunk, len(traceIDs))])
		if err != nil {
			return nil, err
		}
		entries, err := buildEntries(ctx, tx, ch, liveSpans(events))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if ref := e.row.ConversationRef; ref != nil && missing[*ref] {
				found = append(found, *ref)
				delete(missing, *ref)
			}
		}
	}
	return found, nil
}
