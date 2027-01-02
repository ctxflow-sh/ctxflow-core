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
    AS d(id, name, deleted_at, purging);

-- name: PendingImpact :one
-- What a "Delete now" takes, for something pending deletion: counts only. For an organization the database checks
-- that user_id is an owner. A count the scope cannot hold is NULL in the
-- function; has_* says so, because the reader cannot tell a NULL from a 0 once it is a Go integer.
SELECT i.status::text AS status,
       (i.projects IS NOT NULL)::boolean AS has_projects, coalesce(i.projects, 0)::bigint AS projects,
       (i.environments IS NOT NULL)::boolean AS has_environments, coalesce(i.environments, 0)::bigint AS environments,
       coalesce(i.spans, 0)::bigint AS spans, coalesce(i.active_keys, 0)::bigint AS active_keys,
       i.last_ingest::timestamptz AS last_ingest
FROM ctxflow_pending_impact(
    @scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, sqlc.narg('user_id')::text
) AS i(status, projects, environments, spans, active_keys, last_ingest);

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
FROM ctxflow_purge_due(@due_limit::int) AS d(scope, tenant_id, project_id, environment_id);

-- name: PurgeStep :one
-- One bounded step on one target: one transaction in the database.
SELECT s.rows_deleted::bigint AS rows_deleted, s.finished::boolean AS finished
FROM ctxflow_purge_step(@scope::text, @tenant_id::text, sqlc.narg('project_id')::text, sqlc.narg('environment_id')::text, @batch::int)
    AS s(rows_deleted, finished);

-- name: CancelPendingInvitations :exec
-- Cancels the pending invitations of an organization: its delete takes them with it.
UPDATE invitation SET status = 'canceled' WHERE organization_id = @organization_id AND status = 'pending';

-- name: MoveActiveSessions :exec
-- Moves every session that has the organization active to the oldest live organization of its user, or to none. The
-- organization is already marked in this transaction, so it is never the target.
UPDATE session s
SET active_organization_id = (
    SELECT m.organization_id FROM member m
    WHERE m.user_id = s.user_id AND NOT ctxflow_organization_deleted(m.organization_id)
    ORDER BY m.created_at ASC, m.id ASC LIMIT 1)
WHERE s.active_organization_id = @organization_id;

-- name: OldestLiveOrganization :one
-- The oldest organization of a user that is not marked deleted: where their sessions start. No row for none.
SELECT m.organization_id
FROM member m
WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(m.organization_id)
ORDER BY m.created_at ASC, m.id ASC
LIMIT 1;

-- name: ListPendingOrganizations :many
-- The organizations of a user, as owner, in their grace period with the purge not started.
SELECT p.id::text AS id, p.name::text AS name, p.requested_at::timestamptz AS requested_at, p.purging::boolean AS purging
FROM ctxflow_pending_organizations(@user_id::text) AS p(id, name, requested_at, purging);

-- name: LockOrganizationsOf :exec
-- Locks the organizations of a user by id: the order the member_keep_owner trigger takes them in.
SELECT o.id FROM organization o
WHERE o.id IN (SELECT m.organization_id FROM member m WHERE m.user_id = @user_id)
ORDER BY o.id FOR UPDATE;

-- name: AccountOrganizations :many
-- The organizations of a user that are not marked deleted, with their member and owner counts.
SELECT o.id, o.name,
       (SELECT count(*) FROM member x WHERE x.organization_id = o.id)::bigint AS members,
       (SELECT count(*) FROM member x WHERE x.organization_id = o.id AND 'owner' = ANY (string_to_array(x.role, ',')))::bigint AS owners,
       ('owner' = ANY (string_to_array(m.role, ',')))::boolean AS is_owner
FROM member m
JOIN organization o ON o.id = m.organization_id
WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(o.id)
ORDER BY o.name;

-- name: MemberRoles :many
-- The roles of the members of an organization other than one user (all of them for an empty user id).
SELECT role FROM member WHERE organization_id = @organization_id AND user_id <> @except_user_id;

-- name: PendingInvitationCount :one
SELECT count(*)::bigint FROM invitation WHERE organization_id = @organization_id AND status = 'pending';

-- name: LiveProjectIDs :many
-- The live projects of a tenant (the ledger tables are isolated by project, so the counts go one project at a time).
SELECT id FROM project WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY id;

-- name: LiveTargetName :one
-- The name of a live organization, project or environment of the tenant, empty when there is none (an environment is only
-- visible with app.project_id set).
SELECT coalesce(CASE @scope::text
    WHEN 'organization' THEN (SELECT o.name FROM organization o WHERE o.id = @tenant_id::text)
    WHEN 'project' THEN (SELECT p.name FROM project p WHERE p.tenant_id = @tenant_id::text AND p.id = @project_id::text)
    ELSE (SELECT e.name FROM environment e
          WHERE e.tenant_id = @tenant_id::text AND e.project_id = @project_id::text AND e.id = @environment_id::text)
END, '')::text AS name;
