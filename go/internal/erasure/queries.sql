-- name: FindProject :one
-- The project when it is a live project of the tenant (the row policy hides a deleted one).
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: PendingOf :one
-- The pending erasure of the user, if any.
SELECT id, requested_at FROM end_user_erasure
WHERE tenant_id = @tenant_id AND project_id = @project_id AND user_ref = @user_ref AND status = 'pending';

-- name: ListPending :many
-- The pending erasures of the project, oldest first, with the name and email of who requested each (NULL when the
-- member no longer exists).
SELECT x.user_ref, x.requested_at, u.name AS requester_name, u.email AS requester_email
FROM end_user_erasure x
LEFT JOIN "user" u ON u.id = x.requested_by
WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.status = 'pending'
ORDER BY x.requested_at, x.id;

-- name: FoundTraces :many
-- The traces of the user per live environment, found by the end-user lookup.
WITH m AS (
    SELECT e.id AS env_id, e.name AS env_name, t.trace_id
    FROM environment e
    CROSS JOIN LATERAL ctxflow_end_user_traces(e.tenant_id, e.project_id, e.id, @user_ref::text, @keys::text[]) AS t(trace_id)
    WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.deleted_at IS NULL
)
SELECT m.env_id::text AS env_id, m.env_name::text AS environment, array_agg(m.trace_id)::text[] AS trace_ids
FROM m GROUP BY m.env_id, m.env_name ORDER BY m.env_name;

-- name: FoundTracesPending :many
-- The traces a pending erasure of the user hides, per live environment.
WITH m AS (
    SELECT e.id AS env_id, e.name AS env_name, x.trace_id
    FROM end_user_erasure_trace x
    JOIN end_user_erasure r ON r.id = x.erasure_id
    JOIN environment e ON e.tenant_id = x.tenant_id AND e.project_id = x.project_id AND e.id = x.environment_id AND e.deleted_at IS NULL
    WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.status = 'pending' AND r.user_ref = @user_ref::text
)
SELECT m.env_id::text AS env_id, m.env_name::text AS environment, array_agg(m.trace_id)::text[] AS trace_ids
FROM m GROUP BY m.env_id, m.env_name ORDER BY m.env_name;

-- name: RequestErasure :many
-- ctxflow_erasure_request: records the request, lists the traces and deletes their span rows. One row per environment.
SELECT erasure_id::text AS erasure_id, environment_id::text AS environment_id
FROM ctxflow_erasure_request(@tenant_id::text, @project_id::text, @user_ref::text, @requested_by::text, @keys::text[]);

-- name: RequestedAt :one
SELECT requested_at FROM end_user_erasure WHERE id = @id;

-- name: ListErasureTraces :many
-- The traces of an erasure, per environment.
SELECT environment_id, trace_id FROM end_user_erasure_trace WHERE erasure_id = @erasure_id;

-- name: CancelErasure :many
-- ctxflow_erasure_cancel: cancels the pending erasure. One row per environment it covered.
SELECT environment_id::text AS environment_id
FROM ctxflow_erasure_cancel(@tenant_id::text, @project_id::text, @user_ref::text, @cancelled_by::text);

-- name: ListDueErasures :many
-- The requests past their grace period (cross-tenant, through the purger's function).
SELECT id::text AS id, tenant_id::text AS tenant_id, project_id::text AS project_id FROM ctxflow_erasure_due(@max_rows::integer);

-- name: ErasureStep :one
-- One bounded step of an erasure: complete once nothing is left.
SELECT rows_done::bigint AS rows_done, complete::boolean AS complete FROM ctxflow_erasure_step(@id::text, @batch::integer, @keys::text[]);

-- name: FinishErasure :one
-- Closes the request. False: a span arrived since the last step.
SELECT ctxflow_erasure_finish(@id::text)::boolean AS done;
