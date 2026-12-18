-- name: MarkDeleted :one
-- ctxflow_mark_deleted: the time of the mark, or NULL when the live target does not exist. The transaction has
-- app.tenant_id set.
SELECT ctxflow_mark_deleted(
    @scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, @requested_by::text
)::timestamptz AS at;

-- name: CancelDeletion :one
-- ctxflow_cancel_deletion: 'restored', or why not.
SELECT ctxflow_cancel_deletion(
    @scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, @cancelled_by::text
)::text AS status;

-- name: ExpediteDeletion :one
-- ctxflow_expedite_deletion: 'expedited', or why not. Idempotent.
SELECT ctxflow_expedite_deletion(
    @scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, @expedited_by::text
)::text AS status;

-- name: ListPendingDeletions :many
-- The environments of a project, or the projects of the tenant, in their grace period (the row policies hide them).
SELECT d.id::text AS id, d.name::text AS name, d.deleted_at::timestamptz AS deleted_at, d.purging::boolean AS purging
FROM ctxflow_pending_deletions(@scope::text, @tenant_id::text, sqlc.narg('project_id')::text)
    AS d(id text, name text, deleted_at timestamp with time zone, purging boolean);

-- name: PendingImpact :one
-- What a "Delete now" takes, for something pending deletion: counts only. A count the scope cannot hold is NULL in the
-- function; has_* says so, because the reader cannot tell a NULL from a 0 once it is a Go integer.
SELECT i.status::text AS status,
       (i.projects IS NOT NULL)::boolean AS has_projects, coalesce(i.projects, 0)::bigint AS projects,
       (i.environments IS NOT NULL)::boolean AS has_environments, coalesce(i.environments, 0)::bigint AS environments,
       coalesce(i.spans, 0)::bigint AS spans, coalesce(i.active_keys, 0)::bigint AS active_keys,
       i.last_ingest::timestamptz AS last_ingest
FROM ctxflow_pending_impact(
    @scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, NULL::text
) AS i(status text, projects bigint, environments bigint, spans numeric, active_keys bigint, last_ingest timestamp with time zone);

-- name: CountCovered :one
-- Counts of the live environments a delete covers: the project (and the environment) narrow them, the tenant always.
WITH covered AS (
    SELECT e.tenant_id, e.project_id, e.id
    FROM environment e
    WHERE e.tenant_id = @tenant_id
      AND e.deleted_at IS NULL
      AND (sqlc.narg('project_id')::text IS NULL OR e.project_id = sqlc.narg('project_id')::text)
      AND (sqlc.narg('environment_id')::text IS NULL OR e.id = sqlc.narg('environment_id')::text)
)
SELECT
    (SELECT count(*) FROM covered)::bigint AS environments,
    (SELECT coalesce(sum(h.seq), 0)
       FROM evidence_chain_head h
       JOIN covered c ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.id = h.environment_id)::bigint AS spans,
    (SELECT count(*)
       FROM api_key k
       JOIN covered c ON c.tenant_id = k.tenant_id AND c.project_id = k.project_id AND c.id = k.environment_id
      WHERE k.revoked_at IS NULL)::bigint AS keys,
    (SELECT max((SELECT ev.received_at FROM evidence_event ev
                  WHERE ev.tenant_id = h.tenant_id AND ev.project_id = h.project_id
                    AND ev.environment_id = h.environment_id AND ev.seq = h.seq))
       FROM evidence_chain_head h
       JOIN covered c ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.id = h.environment_id)::timestamptz AS last_ingest;

-- name: ProjectExists :one
-- True when the live project is visible to the transaction.
SELECT EXISTS (SELECT 1 FROM project WHERE id = @project_id AND tenant_id = @tenant_id) AS found;

-- name: ListDue :many
-- Everything past its grace period, environments first (cross-tenant, through the purger's function). An id the scope
-- has not is the empty string.
SELECT d.scope::text AS scope, d.tenant_id::text AS tenant_id, coalesce(d.project_id, '')::text AS project_id, coalesce(d.environment_id, '')::text AS environment_id
FROM ctxflow_purge_due(@due_limit::int) AS d(scope text, tenant_id text, project_id text, environment_id text);

-- name: PurgeStep :one
-- One bounded step on one target: one transaction in the database.
SELECT s.rows_deleted::bigint AS rows_deleted, s.finished::boolean AS finished
FROM ctxflow_purge_step(@scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, @batch::int)
    AS s(rows_deleted bigint, finished boolean);
