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
-- What each live environment holds of the user: the traces found by the end-user lookup, and the scores the user gave
-- (source end_user or api with the user as author, current and replaced, on any trace). An environment with neither has a row too.
WITH given AS (
    SELECT s.environment_id, count(*) AS scores
    FROM score s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.source IN ('end_user', 'api') AND s.author_key = @user_ref::text
    GROUP BY s.environment_id
)
SELECT e.id::text AS env_id, e.name::text AS environment,
    ARRAY(SELECT t.trace_id FROM ctxflow_end_user_traces(e.tenant_id, e.project_id, e.id, @user_ref::text) AS t(trace_id))::text[] AS trace_ids,
    coalesce(g.scores, 0)::int AS scores
FROM environment e
LEFT JOIN given g ON g.environment_id = e.id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.deleted_at IS NULL
ORDER BY e.name;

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
FROM ctxflow_erasure_request(@tenant_id::text, @project_id::text, @user_ref::text, @requested_by::text);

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
SELECT rows_done::bigint AS rows_done, complete::boolean AS complete FROM ctxflow_erasure_step(@id::text, @batch::integer);

-- name: FinishErasure :one
-- Closes the request, adding to its counts the conversation scores deleted with it. False: a span arrived since the last
-- step.
SELECT ctxflow_erasure_finish(@id::text, @conversation_scores::bigint)::boolean AS done;

-- name: LockProjectErasures :exec
-- Held until the transaction ends: requests, cancellations and closings of one project go one after the other. It is
-- taken before any row lock, and blocks neither the ingest nor the writers of scores.
SELECT pg_advisory_xact_lock(hashtextextended('ctxflow:erasure:' || @project_id::text, 0));

-- name: ListEndedConversations :many
-- The scored conversations of the environments that have no span left.
WITH scored AS (
    SELECT DISTINCT c.environment_id, c.conversation_ref FROM score c
    WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = ANY(@environment_ids::text[])
      AND c.conversation_ref IS NOT NULL
)
SELECT d.environment_id, d.conversation_ref::text AS conversation_ref FROM scored d
WHERE NOT EXISTS (SELECT 1 FROM span p
                   WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                     AND p.environment_id = d.environment_id AND p.conversation_ref = d.conversation_ref);

-- name: ListPendingTraces :many
-- The traces of the environment that the other pending requests hide: a cancellation can bring them back, and a closing
-- settles their conversations.
SELECT t.trace_id
FROM end_user_erasure x
JOIN end_user_erasure_trace t ON t.erasure_id = x.id
WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.status = 'pending' AND x.id <> @closing_id
  AND t.environment_id = @environment_id
ORDER BY t.trace_id;

-- name: DeleteConversationScores :execrows
-- The condition of ListEndedConversations is repeated: a turn can have arrived since the list was read. A score is only
-- written for a conversation with a committed span, so every score this statement sees has its turn in sight of it.
DELETE FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = ANY(@conversation_refs::text[])
  AND NOT EXISTS (SELECT 1 FROM span p
                   WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                     AND p.environment_id = @environment_id AND p.conversation_ref = s.conversation_ref);

-- name: ListUserTraces :many
-- The traces of the user of a request: the ones it lists and the ones that arrived since and the next step will list.
SELECT t.environment_id, t.trace_id FROM end_user_erasure_trace t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.erasure_id = @erasure_id
UNION
SELECT u.environment_id, u.trace_id FROM end_user_erasure x
JOIN end_user_trace u ON u.tenant_id = x.tenant_id AND u.project_id = x.project_id AND u.user_ref = x.user_ref
WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.id = @erasure_id;

-- name: ListScoredConversations :many
SELECT DISTINCT c.environment_id, c.conversation_ref::text AS conversation_ref FROM score c
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = ANY(@environment_ids::text[])
  AND c.conversation_ref IS NOT NULL;

-- name: DeleteScoresOfUserConversations :execrows
-- Every version of every score of conversations the erased user took part in, whoever else did.
DELETE FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = ANY(@conversation_refs::text[]);

-- name: AddErasureScores :exec
-- Adds to the counts of a pending request the scores deleted outside its steps.
SELECT ctxflow_erasure_add_scores(@id::text, @scores::bigint);
