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

// Of the conversations given, the ones with no turn to show: no span received at or after the retention floor outside
// the traces pending erasure. Each ref probes span_conversation_ref_idx; with no floor and no trace pending no ref does.
const hiddenConversationsSQL = `select r.ref
from unnest($4::text[]) as r(ref)
where ($5::boolean or exists (select 1 from end_user_erasure_trace h
                              where h.tenant_id = $1 and h.project_id = $2 and h.environment_id = $3))
  and not exists (
      select 1 from span s
      where s.tenant_id = $1 and s.project_id = $2 and s.environment_id = $3 and s.conversation_ref = r.ref
        and s.received_at >= $6
        and not exists (select 1 from end_user_erasure_trace h
                        where h.tenant_id = $1 and h.project_id = $2 and h.environment_id = $3 and h.trace_id = s.trace_id))`

// HiddenScoreConversations returns the refs among refs of the conversations of the environment whose scores do not show:
// retention or a pending erasure left them with no turn, or a user with a pending erasure took part in them. The transaction is in the project.
func HiddenScoreConversations(ctx context.Context, tx TenantTx, env Environment, refs []string) ([]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	rows, err := Q(tx).Query(ctx, hiddenConversationsSQL,
		env.TenantID, env.ProjectID, env.EnvironmentID, refs, env.Floor != nil, env.ReceivedFrom())
	if err != nil {
		return nil, fmt.Errorf("db: hidden conversations: %w", err)
	}
	hidden, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("db: hidden conversations: %w", err)
	}
	pending, err := PendingConversations(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if slices.Contains(pending, ref) && !slices.Contains(hidden, ref) {
			hidden = append(hidden, ref)
		}
	}
	return hidden, nil
}
