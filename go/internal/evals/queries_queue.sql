-- name: ProjectQueueCounts :one
-- The queues of the live environments of a project: the ones not archived, and all of them.
SELECT count(*) FILTER (WHERE q.archived_at IS NULL) AS active, count(*) AS total
FROM annotation_queue q
JOIN environment e
  ON e.tenant_id = q.tenant_id AND e.project_id = q.project_id AND e.id = q.environment_id AND e.deleted_at IS NULL
WHERE q.tenant_id = @tenant_id AND q.project_id = @project_id;

-- name: DeleteQueue :execrows
-- Its items go with it, by their foreign key.
DELETE FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id;

-- name: CreateQueue :one
INSERT INTO annotation_queue (id, tenant_id, project_id, environment_id, name, score_config_ids, created_by)
VALUES (@id, @tenant_id, @project_id, @environment_id, @name, @score_config_ids, @created_by)
RETURNING *;

-- name: ListEnvironmentQueues :many
-- The queues of an environment, oldest first; the archived ones only on request.
SELECT *
FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND (@include_archived::boolean OR archived_at IS NULL)
ORDER BY created_at, id;

-- name: GetQueue :one
SELECT *
FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id;

-- name: GetQueueForUpdate :one
-- A queue held until the transaction ends: the writers that add items to it take their turn.
SELECT *
FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
FOR NO KEY UPDATE;

-- name: SetQueueName :one
UPDATE annotation_queue SET name = @name
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
RETURNING *;

-- name: SetQueueArchived :one
-- A queue that is archived already keeps its first time.
UPDATE annotation_queue SET archived_at = coalesce(archived_at, now())
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
RETURNING *;

-- name: CountItemsByStatus :many
-- The items of each queue by status, without the ones a pending erasure hides. Narrows on (queue_id, trace_id).
SELECT i.queue_id, i.status, count(*) AS items
FROM annotation_queue_item i
WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.environment_id = @environment_id
  AND i.queue_id = ANY(@queue_ids::text[])
  AND NOT EXISTS (
      SELECT 1 FROM end_user_erasure_trace e
      WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
        AND e.trace_id = i.trace_id)
GROUP BY i.queue_id, i.status;

-- name: CountQueueItems :one
SELECT count(*) AS items
FROM annotation_queue_item
WHERE tenant_id = @tenant_id AND project_id = @project_id AND queue_id = @queue_id;

-- name: ListQueuedTraces :many
-- The traces among the given ones that the queue holds already.
SELECT trace_id
FROM annotation_queue_item
WHERE tenant_id = @tenant_id AND project_id = @project_id AND queue_id = @queue_id AND trace_id = ANY(@trace_ids::text[]);

-- name: ListPresentTraces :many
-- The traces among the given ones that have a span to show: each one probes span_identity_idx.
SELECT t.trace_id::text AS trace_id
FROM unnest(@trace_ids::text[]) AS t(trace_id)
WHERE EXISTS (
    SELECT 1 FROM span s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
      AND s.trace_id = t.trace_id AND s.received_at >= @received_from)
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace e
    WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
      AND e.trace_id = t.trace_id);

-- name: InsertQueueItems :execrows
-- Adds the entries in their order; a trace the queue holds already is left as it is.
INSERT INTO annotation_queue_item (id, tenant_id, project_id, environment_id, queue_id, trace_id)
SELECT i.id, @tenant_id, @project_id, @environment_id, @queue_id, i.trace_id
FROM jsonb_to_recordset(@items::jsonb) AS i(id uuid, trace_id text)
ON CONFLICT (queue_id, trace_id) DO NOTHING;

-- name: ListQueueItems :many
-- A keyset page of the items of a queue, in the order they were added.
SELECT i.*
FROM annotation_queue_item i
WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.environment_id = @environment_id
  AND i.queue_id = @queue_id
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')::text)
  AND (i.created_at, i.id) > (@after_at::timestamptz, @after_id::uuid)
  AND NOT EXISTS (
      SELECT 1 FROM end_user_erasure_trace e
      WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
        AND e.trace_id = i.trace_id)
ORDER BY i.created_at, i.id
LIMIT @page_limit::int;

-- name: ItemSources :many
-- The sources that scored the trace of each closed item, leaving out the scores of the person who closed it. Each item
-- probes score_current_uq.
SELECT DISTINCT b.id::uuid AS item_id, s.source
FROM jsonb_to_recordset(@items::jsonb) AS b(id uuid, trace_id text, completed_by text)
JOIN score s ON s.trace_id = b.trace_id
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.superseded_at IS NULL AND s.created_at >= @created_from
  AND NOT (s.source = 'human' AND s.author_key = b.completed_by)
  AND NOT (s.source IN ('end_user', 'api') AND s.author_key = ANY (@hidden_authors::text[]))
ORDER BY item_id, s.source;

-- name: LockQueueItem :one
-- An item of the queue, locked until the transaction ends. held is true when the user has its reservation now. An item a
-- pending erasure hides is not found.
SELECT sqlc.embed(i),
    coalesce(i.status = 'pending' AND i.claimed_by = @user_id::text AND i.claimed_until > clock_timestamp(), false)::boolean AS held
FROM annotation_queue_item i
WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.environment_id = @environment_id
  AND i.queue_id = @queue_id AND i.id = @id
  AND NOT EXISTS (
      SELECT 1 FROM end_user_erasure_trace e
      WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
        AND e.trace_id = i.trace_id)
FOR UPDATE OF i;

-- name: RenewQueueItem :one
UPDATE annotation_queue_item SET claimed_until = clock_timestamp() + make_interval(secs => @seconds::int)
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: ReleaseQueueItem :one
UPDATE annotation_queue_item SET claimed_by = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: CloseQueueItem :one
UPDATE annotation_queue_item SET status = @status, completed_by = @user_id::text, completed_at = clock_timestamp(),
    claimed_by = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: AssignQueueItem :one
UPDATE annotation_queue_item SET assigned_to = sqlc.narg('assigned_to')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: AnnotatorExists :one
SELECT EXISTS (
    SELECT 1 FROM member
    WHERE organization_id = @organization_id AND user_id = @user_id AND string_to_array(role, ',') && @annotator_roles::text[]
) AS found;

-- name: LockQueueForWork :one
-- A queue held until the transaction ends by what changes several of its turns. It is the order of the deletions too,
-- which lock the queue before its items.
SELECT *
FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
FOR UPDATE;

-- name: ListQueueConversations :many
-- A keyset page of the conversations of the turns of a queue, in the order their first turn was added, with the totals of
-- the queue. A conversation is named by its ref, a turn without one by its trace. It narrows to the items of the queue
-- (of one conversation when asked), probes span_identity_idx once for each, and only then groups.
WITH turn AS (
    SELECT i.id, i.status, i.created_at, coalesce(c.conversation_ref, i.trace_id) AS conversation_id,
           c.conversation_ref, c.started_at
    FROM annotation_queue_item i
    LEFT JOIN LATERAL (
        SELECT s.conversation_ref, s.started_at FROM span s
        WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
          AND s.trace_id = i.trace_id AND s.received_at >= @received_from AND s.conversation_ref IS NOT NULL
        ORDER BY s.started_at, s.span_id
        LIMIT 1) c ON true
    WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.environment_id = @environment_id
      AND i.queue_id = @queue_id
      AND (sqlc.narg('only')::text IS NULL OR i.trace_id = sqlc.narg('only')::text OR i.trace_id IN (
          SELECT s.trace_id FROM span s
          WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
            AND s.conversation_ref = sqlc.narg('only')::text))
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace e
          WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
            AND e.trace_id = i.trace_id)
), conversation AS (
    SELECT t.conversation_id, max(t.conversation_ref)::text AS conversation_ref,
           min(t.created_at)::timestamptz AS first_added,
           ((array_agg(t.id ORDER BY t.created_at, t.id))[1])::uuid AS first_id,
           array_agg(t.id ORDER BY t.started_at, t.created_at, t.id)::uuid[] AS item_ids,
           bool_and(t.status <> 'pending') AS closed
    FROM turn t
    WHERE sqlc.narg('only')::text IS NULL OR t.conversation_id = sqlc.narg('only')::text
    GROUP BY t.conversation_id
)
SELECT c.conversation_id::text AS conversation_id, coalesce(c.conversation_ref, '')::text AS conversation_ref,
       c.first_added, c.first_id, c.item_ids,
       (SELECT count(*) FROM conversation) AS total,
       (SELECT count(*) FROM conversation a WHERE a.closed) AS done
FROM conversation c
WHERE (c.first_added, c.first_id) > (@after_at::timestamptz, @after_id::uuid)
ORDER BY c.first_added, c.first_id
LIMIT @page_limit::int;

-- name: PickQueueConversation :one
-- The conversation of the turn to work next: one the user holds, else one with a free turn for them where nobody else
-- holds a turn, in the order of ClaimNextQueueItem. Narrows to the pending items of the queue.
WITH turn AS (
    SELECT i.id, i.trace_id, i.created_at, i.assigned_to, i.claimed_by,
           coalesce(i.claimed_until > clock_timestamp(), false) AS claimed,
           coalesce(c.conversation_ref, i.trace_id) AS conversation_id
    FROM annotation_queue_item i
    LEFT JOIN LATERAL (
        SELECT s.conversation_ref FROM span s
        WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
          AND s.trace_id = i.trace_id AND s.received_at >= @received_from AND s.conversation_ref IS NOT NULL
        ORDER BY s.started_at, s.span_id
        LIMIT 1) c ON true
    WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.environment_id = @environment_id
      AND i.queue_id = @queue_id AND i.status = 'pending'
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace e
          WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
            AND e.trace_id = i.trace_id)
), busy AS (
    SELECT DISTINCT conversation_id FROM turn WHERE claimed AND claimed_by <> @user_id::text
)
SELECT t.conversation_id::text AS conversation_id
FROM turn t
WHERE (t.claimed AND t.claimed_by = @user_id::text) OR (
      NOT t.claimed
      AND NOT EXISTS (SELECT 1 FROM busy b WHERE b.conversation_id = t.conversation_id)
      AND (t.assigned_to IS NULL OR t.assigned_to = @user_id::text OR NOT EXISTS (
          SELECT 1 FROM member m
          WHERE m.organization_id = @tenant_id AND m.user_id = t.assigned_to
            AND string_to_array(m.role, ',') && @annotator_roles::text[]))
      AND EXISTS (
          SELECT 1 FROM span s
          WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
            AND s.trace_id = t.trace_id AND s.received_at >= @received_from))
ORDER BY t.claimed DESC, (t.assigned_to IS DISTINCT FROM @user_id::text), t.created_at, t.id
LIMIT 1;

-- name: ListItemsByIDs :many
SELECT *
FROM annotation_queue_item
WHERE tenant_id = @tenant_id AND project_id = @project_id AND queue_id = @queue_id AND id = ANY(@ids::uuid[]);

-- name: LockQueueItems :many
-- Items of one queue, locked in id order until the transaction ends. held: the user has the reservation now; taken:
-- another user has it; free: nobody has it and it is not kept for another annotator.
SELECT i.id, i.trace_id, i.status, i.completed_by,
    coalesce(i.claimed_by = @user_id::text AND i.claimed_until > clock_timestamp(), false)::boolean AS held,
    coalesce(i.claimed_by <> @user_id::text AND i.claimed_until > clock_timestamp(), false)::boolean AS taken,
    (coalesce(i.claimed_until <= clock_timestamp(), true) AND (i.assigned_to IS NULL OR i.assigned_to = @user_id::text
        OR NOT EXISTS (
            SELECT 1 FROM member m
            WHERE m.organization_id = i.tenant_id AND m.user_id = i.assigned_to
              AND string_to_array(m.role, ',') && @annotator_roles::text[])))::boolean AS free
FROM annotation_queue_item i
WHERE i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.queue_id = @queue_id AND i.id = ANY(@ids::uuid[])
ORDER BY i.id
FOR UPDATE OF i;

-- name: ClaimItemsByID :exec
UPDATE annotation_queue_item SET claimed_by = @user_id::text,
    claimed_until = clock_timestamp() + make_interval(secs => @seconds::int)
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::uuid[]);

-- name: ReleaseItemsByID :exec
UPDATE annotation_queue_item SET claimed_by = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::uuid[]);

-- name: CloseItemsByID :exec
UPDATE annotation_queue_item SET status = @status, completed_by = @user_id::text, completed_at = clock_timestamp(),
    claimed_by = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::uuid[]);

-- name: ReleaseOtherClaims :exec
-- A user holds the turns of one conversation of a queue at a time.
UPDATE annotation_queue_item SET claimed_by = NULL, claimed_until = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND queue_id = @queue_id AND claimed_by = @user_id::text
  AND id <> ALL(@kept::uuid[]);

-- name: ListScoredTraces :many
-- The traces among the given ones with a current score of the person. A score of no trace matches none.
SELECT DISTINCT s.trace_id::text AS trace_id
FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.trace_id = ANY(@trace_ids::text[]) AND s.superseded_at IS NULL
  AND s.source = 'human' AND s.author_key = @user_id::text;

-- name: ListConversationTraces :many
-- The traces of a conversation, oldest first: span_conversation_ref_idx.
SELECT s.trace_id
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = @conversation_ref::text AND s.received_at >= @received_from
GROUP BY s.trace_id
ORDER BY min(s.started_at), s.trace_id;
