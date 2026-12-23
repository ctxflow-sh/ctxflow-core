package db

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The score sources whose author is the reference of an end user of the application. An erasure of that user covers the
// scores of these sources that carry their reference; the authors of the other sources (a member, a judge) are not end
// users. The deletion functions and the SQL of the readers name the same two.
const (
	sourceEndUser = "end_user"
	sourceAPI     = "api"
)

const pendingAuthorsSQL = `select user_ref from end_user_erasure
where tenant_id = $1 and project_id = $2 and status = 'pending' and user_ref is not null`

// HiddenAuthors is the end users of a project whose scores are hidden by a pending erasure request. It is never nil,
// so that it can go to a query as an array; a query leaves out
//
//	source in ('end_user', 'api') and author_key = any(<the list>)
//
// and code that already holds a row asks Hides.
type HiddenAuthors []string

// Hides reports whether a score of source by author is one of the hidden ones.
func (h HiddenAuthors) Hides(source, author string) bool {
	return (source == sourceEndUser || source == sourceAPI) && slices.Contains(h, author)
}

// HiddenScoreAuthors reads the hidden authors of the project. Every read and write of scores uses it. The transaction
// is in the project.
func HiddenScoreAuthors(ctx context.Context, tx TenantTx, tenantID, projectID string) (HiddenAuthors, error) {
	rows, err := Q(tx).Query(ctx, pendingAuthorsSQL, tenantID, projectID)
	if err != nil {
		return nil, fmt.Errorf("db: pending erasure users: %w", err)
	}
	authors, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("db: pending erasure users: %w", err)
	}
	return append(HiddenAuthors{}, authors...), nil
}
