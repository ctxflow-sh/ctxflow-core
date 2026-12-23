package db

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// conversationKeys is the span attributes that name a conversation, the one that wins first. Every dialect source is a
// plain copy of a span attribute, so they can be read from a ledger event without unpacking it.
var conversationKeys = func() []string {
	keys := []string{semconv.ConversationID}
	for _, t := range semconv.CompatTargets() {
		if t.Target != semconv.ConversationID {
			continue
		}
		for _, row := range t.Rows {
			keys = append(keys, row.Source)
		}
	}
	return keys
}()

// The conversation key of every span event of some traces, as the projection takes it: the first of the keys that has a
// value, which names a conversation when it is a text. Each trace must probe evidence_event_chain_trace_seq_idx.
const conversationValuesSelect = `select distinct k.value
from %s
cross join lateral (
    -- offset 0 keeps the traces as the outer side. The order makes the planner take the index of the trace: with many
    -- tenants an environment looks tiny to it, and it would else scan the whole environment once for each trace.
    select e.payload from evidence_event e
    where e.tenant_id = $1 and e.project_id = $2 and e.environment_id = $3 and e.trace_id = h.trace_id and e.kind = 'span'
    order by e.trace_id, e.seq offset 0) as e
cross join lateral (
    select a.item -> 'value' ->> 'stringValue' as value
    from jsonb_array_elements(e.payload -> 'span' -> 'attributes') as a(item)
    join unnest($4::text[]) with ordinality as k(key, rank) on a.item ->> 'key' = k.key
    where a.item -> 'value' <> '{}'::jsonb and a.item -> 'value' ->> 'stringValue' is distinct from ''
    order by k.rank limit 1) as k
where k.value is not null`

// Asked before the read of the pending traces, which then does not run in the usual case. Planned with statistics taken
// during a large erasure, that read would cost the compilation of a big plan even with no trace left.
const pendingTracesSQL = `select exists (select 1 from end_user_erasure_trace h
    where h.tenant_id = $1 and h.project_id = $2 and h.environment_id = $3)`

// A request is marked "scanned" by the transaction of its first step.
const startedErasureSQL = `select exists (select 1 from end_user_erasure x
    join end_user_erasure_trace h on h.erasure_id = x.id
    where x.tenant_id = $1 and x.project_id = $2 and x.status = 'pending' and x.counts ? 'scanned'
      and h.environment_id = $3)`

var (
	conversationsOfTracesSQL = fmt.Sprintf(conversationValuesSelect, `unnest($5::text[]) as h(trace_id)`)
	conversationsPendingSQL  = fmt.Sprintf(conversationValuesSelect, `end_user_erasure_trace h`) +
		` and h.tenant_id = $1 and h.project_id = $2 and h.environment_id = $3`
)

// TraceConversations returns the refs of the conversations that the spans of the traces name, read from the ledger: they
// are known also when the span rows are gone. The transaction is in the project.
func TraceConversations(ctx context.Context, tx TenantTx, env Environment, traceIDs []string) ([]string, error) {
	return conversationRefs(ctx, tx, env, conversationsOfTracesSQL,
		env.TenantID, env.ProjectID, env.EnvironmentID, conversationKeys, traceIDs)
}

// PendingConversations returns the refs of the conversations of the environment in which an end user with a pending
// erasure took part: their scores are hidden until no such request is left. The transaction is in the project.
func PendingConversations(ctx context.Context, tx TenantTx, env Environment) ([]string, error) {
	var pending bool
	if err := Q(tx).QueryRow(ctx, pendingTracesSQL, env.TenantID, env.ProjectID, env.EnvironmentID).Scan(&pending); err != nil {
		return nil, fmt.Errorf("db: pending traces: %w", err)
	}
	if !pending {
		// Empty and not nil: a nil slice is a NULL array in SQL, and no ref is different from every element of one.
		return []string{}, nil
	}
	return conversationRefs(ctx, tx, env, conversationsPendingSQL,
		env.TenantID, env.ProjectID, env.EnvironmentID, conversationKeys)
}

// ErasureStarted says whether a pending erasure with traces in the environment has begun to delete. From then on the
// ledger no longer tells every conversation of its user. The transaction is in the project.
func ErasureStarted(ctx context.Context, tx TenantTx, env Environment) (bool, error) {
	var started bool
	err := Q(tx).QueryRow(ctx, startedErasureSQL, env.TenantID, env.ProjectID, env.EnvironmentID).Scan(&started)
	if err != nil {
		return false, fmt.Errorf("db: started erasure: %w", err)
	}
	return started, nil
}

func conversationRefs(ctx context.Context, tx TenantTx, env Environment, sql string, args ...any) ([]string, error) {
	rows, err := Q(tx).Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("db: conversations of traces: %w", err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("db: conversations of traces: %w", err)
	}
	refs := make([]string, len(keys))
	for i, key := range keys {
		refs[i] = wire.StableRef(env.EnvironmentID, wire.BoundKey(key))
	}
	slices.Sort(refs)
	return slices.Compact(refs), nil
}
