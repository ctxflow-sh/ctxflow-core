package spantext

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Service holds the use cases of the stored text.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool}
}

// ProjectStoresText is the "Store text" setting of the project of the chain (false when the project is gone). It is read before a
// request is split, so a project with it off drops the content and keeps the span; the append reads it again, so a
// switch between the two reads writes no text.
func (s *Service) ProjectStoresText(ctx context.Context, c ledger.Context) (bool, error) {
	var on bool
	err := db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: c.ProjectID}, func(ctx context.Context, tx db.TenantTx) (err error) {
		on, err = readStoresText(ctx, tx, c.TenantID, c.ProjectID)
		return err
	})
	return on, err
}

// Hook is the append hook that stores the texts; nil when there are none. It reads the "Store text" setting again in the
// transaction and writes nothing when it is off.
func Hook(c ledger.Context, texts []SpanTexts) ledger.AppendHook {
	if len(texts) == 0 {
		return nil
	}
	return func(ctx context.Context, tx db.TenantTx, spanSeqs []int64, _ ledger.AppendInfo) error {
		rows, contents, err := Rows(texts, spanSeqs)
		if err != nil {
			return err
		}
		on, err := readStoresTextLocked(ctx, tx, c)
		if err != nil || !on {
			return err
		}
		if err := insertContents(ctx, tx, c, contents); err != nil {
			return err
		}
		return insertRows(ctx, tx, c, rows)
	}
}
