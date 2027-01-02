// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package audit

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
)

// exportBatch is how many entries the export reads at a time.
const exportBatch = 500

// Reader reads the trail of an organization.
type Reader struct {
	pool *db.Pool
	now  func() time.Time
}

// NewReader returns a Reader of pool.
func NewReader(pool *db.Pool) *Reader { return &Reader{pool: pool, now: time.Now} }

// List is one page of the entries that pass f, newest first.
func (r *Reader) List(ctx context.Context, tenantID string, f Filter, page pagecursor.Request) (pagecursor.Page[Entry], error) {
	var out pagecursor.Page[Entry]
	after, err := pagecursor.Decode(page.Cursor, position{}, func(p position) bool {
		return p.ID != "" && !p.At.IsZero() && !p.From.IsZero()
	})
	if err != nil {
		return out, err
	}
	f, err = f.window(after.From, r.now())
	if err != nil {
		return out, err
	}
	rows, err := r.read(ctx, tenantID, f, after, page.Limit+1)
	if err != nil {
		return out, err
	}
	return pagecursor.Cut(rows, page.Limit, func(last Entry) string {
		return pagecursor.Encode(position{From: f.From, At: last.OccurredAt, ID: last.ID})
	}), nil
}

// Walk passes every entry that passes f, newest first, to emit in batches. Each batch is read in a transaction of its
// own, so a slow reader holds none. f has its window filled in (see Filter.window).
func (r *Reader) Walk(ctx context.Context, tenantID string, f Filter, emit func([]Entry) error) error {
	var after position
	for {
		rows, err := r.read(ctx, tenantID, f, after, exportBatch)
		if err != nil {
			return err
		}
		// The first batch is passed on even when empty: it is where the caller starts its answer.
		if err := emit(rows); err != nil {
			return err
		}
		if len(rows) < exportBatch {
			return nil
		}
		last := rows[len(rows)-1]
		after = position{From: f.From, At: last.OccurredAt, ID: last.ID}
	}
}

func (r *Reader) read(ctx context.Context, tenantID string, f Filter, after position, limit int) (rows []Entry, err error) {
	err = db.WithTenant(ctx, r.pool, tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		rows, err = readEntries(ctx, tx, f, after, limit)
		return err
	})
	return rows, err
}
