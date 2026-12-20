package ledger

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// readRange is up to readPageSize stored rows after afterSeq and up to toSeq (included), by seq.
func readRange(ctx context.Context, tx db.TenantTx, c Context, afterSeq, toSeq int64) ([]StoredEvent, error) {
	rows, err := New(db.Q(tx)).ChainRange(ctx, ChainRangeParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, AfterSeq: afterSeq, ToSeq: toSeq, PageSize: readPageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("ledger: read range: %w", err)
	}
	out := make([]StoredEvent, len(rows))
	for i, r := range rows {
		out[i] = StoredEvent(r)
	}
	return out, nil
}

// SeenContent is the content hashes of the resource and scope events of a seq range, by kind.
type SeenContent struct {
	Resources []string
	Scopes    []string
}

// readSeenContent is the resource and scope contents stored in (afterSeq, toSeq]: what a verification that resumes has
// seen already.
func readSeenContent(ctx context.Context, tx db.TenantTx, c Context, afterSeq, toSeq int64) (SeenContent, error) {
	rows, err := New(db.Q(tx)).ChainContentSeen(ctx, ChainContentSeenParams{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, AfterSeq: afterSeq, ToSeq: toSeq,
	})
	if err != nil {
		return SeenContent{}, fmt.Errorf("ledger: read seen content: %w", err)
	}
	var seen SeenContent
	for _, r := range rows {
		if r.Kind == KindResource {
			seen.Resources = append(seen.Resources, r.ContentHash)
		} else {
			seen.Scopes = append(seen.Scopes, r.ContentHash)
		}
	}
	return seen, nil
}
