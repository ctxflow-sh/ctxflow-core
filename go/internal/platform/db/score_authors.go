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

// The conversations of an environment that a pending erasure hides: of the ones the requests recorded as scored, those
// with no span that shows. Only a request leaves a scored conversation in that state: retention deletes its scores with
// its last spans.
const hiddenConversationsSQL = `select distinct c.ref
from end_user_erasure x cross join lateral jsonb_to_recordset(x.counts -> 'conversations') as c(environment_id text, ref text)
where x.tenant_id = $1 and x.project_id = $2 and x.status = 'pending' and c.environment_id = $3
  and not exists (
      select 1 from span s
      where s.tenant_id = $1 and s.project_id = $2 and s.environment_id = $3 and s.conversation_ref = c.ref
        and not exists (select 1 from end_user_erasure_trace h
                        where h.tenant_id = $1 and h.project_id = $2 and h.environment_id = $3 and h.trace_id = s.trace_id))`

// HiddenScoreConversations reads the refs of the hidden conversations of the environment. It is never nil, so that it
// can go to a query as an array. The transaction is in the project.
func HiddenScoreConversations(ctx context.Context, tx TenantTx, tenantID, projectID, environmentID string) ([]string, error) {
	rows, err := Q(tx).Query(ctx, hiddenConversationsSQL, tenantID, projectID, environmentID)
	if err != nil {
		return nil, fmt.Errorf("db: hidden conversations: %w", err)
	}
	refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("db: hidden conversations: %w", err)
	}
	return append([]string{}, refs...), nil
}
