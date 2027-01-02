-- name: ListRules :many
-- The rules of a project in environments that are not deleted, oldest first, each with the start of its open episode.
SELECT sqlc.embed(r), o.started_at AS open_since,
    ARRAY(SELECT ch.id FROM alert_rule_channel rc
        JOIN alert_channel ch ON ch.tenant_id = rc.tenant_id AND ch.project_id = rc.project_id AND ch.id = rc.channel_id
        WHERE rc.rule_id = r.id ORDER BY ch.created_at, ch.id)::text[] AS channel_ids
FROM alert_rule r
JOIN environment e ON e.tenant_id = r.tenant_id AND e.project_id = r.project_id AND e.id = r.environment_id AND e.deleted_at IS NULL
LEFT JOIN alert_episode o ON o.rule_id = r.id AND o.ended_at IS NULL
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.deleted_at IS NULL
  AND (@environment_id::text = '' OR r.environment_id = @environment_id::text)
  AND (@id::text = '' OR r.id = @id::text)
ORDER BY r.created_at, r.id;

-- name: LockRule :one
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND deleted_at IS NULL
FOR UPDATE;

-- name: LockDueRule :one
-- The rule of an evaluation, when it is still due and was not changed after it was read. Another evaluator that holds it
-- is skipped.
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
  AND deleted_at IS NULL AND enabled AND next_eval_at <= now() AND updated_at = @updated_at
FOR UPDATE SKIP LOCKED;

-- name: InsertRule :one
INSERT INTO alert_rule (id, tenant_id, project_id, environment_id, name, metric, stat, comparator, threshold,
    window_seconds, min_samples, severity, repeat_seconds, created_by)
VALUES (@id, @tenant_id, @project_id, @environment_id, @name, @metric, @stat, @comparator, @threshold,
    @window_seconds, @min_samples, @severity, sqlc.narg('repeat_seconds'), sqlc.narg('created_by'))
RETURNING *;

-- name: UpdateRule :exec
-- What the user changes, with the state the change resets.
UPDATE alert_rule
SET name = @name, metric = @metric, stat = @stat, comparator = @comparator, threshold = @threshold,
    window_seconds = @window_seconds, min_samples = @min_samples, severity = @severity,
    repeat_seconds = sqlc.narg('repeat_seconds'), enabled = @enabled, silenced_until = sqlc.narg('silenced_until'),
    next_eval_at = @next_eval_at, last_evaluated_at = sqlc.narg('last_evaluated_at'),
    last_outcome = sqlc.narg('last_outcome'), last_value = sqlc.narg('last_value'), ok_streak = @ok_streak,
    updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: SaveEvaluation :exec
UPDATE alert_rule
SET last_evaluated_at = @last_evaluated_at, last_outcome = @last_outcome::text, last_value = sqlc.narg('last_value'),
    ok_streak = @ok_streak, next_eval_at = @next_eval_at
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: PostponeRule :exec
-- A rule whose reading did not finish (slow) or failed (no outcome) is due again at next_eval_at.
UPDATE alert_rule
SET last_outcome = coalesce(sqlc.narg('last_outcome')::text, last_outcome), next_eval_at = @next_eval_at
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: DeleteRule :execrows
-- The rule is only marked: its episodes stay.
UPDATE alert_rule SET deleted_at = now(), enabled = false, updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND deleted_at IS NULL;

-- name: DropPendingDeliveries :exec
-- What was not sent yet of the episodes of a rule.
DELETE FROM alert_delivery d
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.status = 'pending'
  AND d.episode_id IN (SELECT e.id FROM alert_episode e
      WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.rule_id = @rule_id);

-- name: CountOrganizationRules :one
-- Every project of the organization of the transaction.
SELECT ctxflow_alert_rule_count()::bigint AS total;

-- name: LockRuleLimit :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: LiveEnvironment :one
SELECT e.name AS environment, p.name AS project
FROM environment e
JOIN project p ON p.tenant_id = e.tenant_id AND p.id = e.project_id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: OpenEpisode :one
SELECT * FROM alert_episode
WHERE tenant_id = @tenant_id AND project_id = @project_id AND rule_id = @rule_id AND ended_at IS NULL;

-- name: InsertEpisode :exec
INSERT INTO alert_episode (id, tenant_id, project_id, environment_id, rule_id, started_at, first_value, last_value,
    worst_value, silenced, last_sent_at)
VALUES (@id, @tenant_id, @project_id, @environment_id, @rule_id, @started_at, @first_value, @last_value, @worst_value,
    @silenced, sqlc.narg('last_sent_at'));

-- name: UpdateEpisode :exec
UPDATE alert_episode
SET ended_at = sqlc.narg('ended_at'), end_reason = sqlc.narg('end_reason'), last_value = @last_value,
    worst_value = @worst_value, last_sent_at = sqlc.narg('last_sent_at')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: ListEpisodes :many
-- The open or the closed episodes of a project, newest first, after a position. The condition on the end of the
-- episode and the order are the ones of the indexes, so a page reads no more than it returns. A deleted rule keeps
-- its episodes here.
SELECT sqlc.embed(o), r.name AS rule_name, r.metric AS rule_metric, r.stat AS rule_stat,
    r.severity AS rule_severity,
    (r.deleted_at IS NOT NULL)::boolean AS rule_deleted
FROM alert_episode o
JOIN alert_rule r ON r.tenant_id = o.tenant_id AND r.project_id = o.project_id AND r.id = o.rule_id
JOIN environment e ON e.tenant_id = o.tenant_id AND e.project_id = o.project_id AND e.id = o.environment_id AND e.deleted_at IS NULL
WHERE o.tenant_id = @tenant_id AND o.project_id = @project_id
  AND (@environment_id::text = '' OR o.environment_id = @environment_id::text)
  AND (@rule_id::text = '' OR o.rule_id = @rule_id::text)
  AND (o.ended_at IS NULL)::integer = @open::int
  AND o.started_at <= @after_at::timestamptz AND (o.started_at < @after_at::timestamptz OR o.id > @after_id::text)
ORDER BY o.started_at DESC, o.id
LIMIT @row_limit::int;

-- name: EpisodeDeliveries :many
-- The newest delivery of each episode to each channel, with the channel, the channels oldest first.
SELECT l.episode_id::text AS episode_id, c.id AS channel_id, c.name AS channel_name, c.type AS channel_type,
    l.event, l.status, l.attempts, l.last_status, l.last_reason, l.sent_at, l.created_at
FROM (
    SELECT DISTINCT ON (d.episode_id, d.channel_id) d.*
    FROM alert_delivery d
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.episode_id = ANY(@episode_ids::text[])
    ORDER BY d.episode_id, d.channel_id, d.created_at DESC, d.id DESC
) AS l
JOIN alert_channel c ON c.tenant_id = l.tenant_id AND c.project_id = l.project_id AND c.id = l.channel_id
ORDER BY l.episode_id, c.created_at, c.id;

-- name: DueRules :many
-- The due rules of every tenant (a function that crosses tenants).
SELECT d.id::text AS id, d.tenant_id::text AS tenant_id, d.environment_id::text AS environment_id
FROM ctxflow_alert_due_rules(@row_limit::int) AS d(id, tenant_id, environment_id);

-- name: RulesByID :many
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::text[]) AND deleted_at IS NULL;

-- name: PurgeAlerts :one
SELECT ctxflow_alert_purge(@row_limit::int, @days::int)::bigint AS deleted;

-- name: ListChannels :many
-- The channels of a project, oldest first; with an id, that one.
SELECT * FROM alert_channel
WHERE tenant_id = @tenant_id AND project_id = @project_id AND (@id::text = '' OR id = @id::text)
ORDER BY created_at, id;

-- name: LastDeliveries :many
-- The newest delivery of each channel.
SELECT n.* FROM alert_delivery n
WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.id IN (
    SELECT l.id FROM unnest(@channel_ids::text[]) AS c(channel)
    CROSS JOIN LATERAL (
        SELECT d.id FROM alert_delivery d WHERE d.channel_id = c.channel ORDER BY d.created_at DESC LIMIT 1
    ) AS l
);

-- name: LockChannel :one
SELECT * FROM alert_channel
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
FOR UPDATE;

-- name: HoldChannels :many
-- The channels of the project among the ids, which stay until the transaction ends.
SELECT id FROM alert_channel
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::text[])
FOR KEY SHARE;

-- name: CountChannels :one
SELECT count(*)::bigint FROM alert_channel WHERE tenant_id = @tenant_id AND project_id = @project_id;

-- name: InsertChannel :one
INSERT INTO alert_channel (id, tenant_id, project_id, name, type, recipients, target_sealed, target_hint,
    signing_sealed, created_by)
VALUES (@id, @tenant_id, @project_id, @name, @type, @recipients::text[], sqlc.narg('target_sealed'), @target_hint,
    sqlc.narg('signing_sealed'), sqlc.narg('created_by'))
RETURNING *;

-- name: UpdateChannel :exec
UPDATE alert_channel
SET name = @name, recipients = @recipients::text[], target_sealed = sqlc.narg('target_sealed'),
    target_hint = @target_hint, signing_sealed = sqlc.narg('signing_sealed'), updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: DeleteChannel :execrows
DELETE FROM alert_channel WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: VerifiedMembers :many
-- The members of the organization among the users that have a verified email.
SELECT m.user_id, u.email
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.organization_id = @organization_id AND m.user_id = ANY(@user_ids::text[]) AND u.email_verified
ORDER BY u.email;

-- name: ProjectName :one
SELECT name FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: HoldRuleChannels :many
-- The channels of a rule, which stay until the transaction ends.
SELECT ch.id FROM alert_rule_channel rc
JOIN alert_channel ch ON ch.tenant_id = rc.tenant_id AND ch.project_id = rc.project_id AND ch.id = rc.channel_id
WHERE rc.tenant_id = @tenant_id AND rc.project_id = @project_id AND rc.rule_id = @rule_id
ORDER BY ch.id
FOR KEY SHARE OF ch;

-- name: ClearRuleChannels :exec
DELETE FROM alert_rule_channel WHERE tenant_id = @tenant_id AND project_id = @project_id AND rule_id = @rule_id;

-- name: AddRuleChannels :exec
INSERT INTO alert_rule_channel (tenant_id, project_id, rule_id, channel_id)
SELECT @tenant_id, @project_id, @rule_id, unnest(@channel_ids::text[]);

-- name: InsertDelivery :exec
INSERT INTO alert_delivery (id, tenant_id, project_id, episode_id, channel_id, event, payload, status, attempts,
    last_status, last_reason, sent_at)
VALUES (@id, @tenant_id, @project_id, sqlc.narg('episode_id'), @channel_id, @event, @payload, @status, @attempts,
    sqlc.narg('last_status'), @last_reason, sqlc.narg('sent_at'));

-- name: DueDeliveries :many
-- The due deliveries of every tenant (a function that crosses tenants).
SELECT d.id::text AS id, d.tenant_id::text AS tenant_id, d.project_id::text AS project_id, d.gone::text AS gone
FROM ctxflow_alert_due_deliveries(@row_limit::int) AS d(id, tenant_id, project_id, gone);

-- name: LockDueDelivery :one
-- A delivery that is still due. Another sender that holds it is skipped.
SELECT * FROM alert_delivery
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
  AND status = 'pending' AND next_attempt_at <= now()
FOR UPDATE SKIP LOCKED;

-- name: DeliveryOrder :one
-- Whether a delivery may be sent now, so that a channel never gets an older event of an episode after a newer one:
-- superseded, when it tells a breach that is over or that a newer delivery tells again; waiting, while an older one of
-- the same episode and channel is being sent.
SELECT
    (d.event IN ('firing', 'repeat') AND (
        EXISTS (SELECT 1 FROM alert_episode a
                WHERE a.tenant_id = d.tenant_id AND a.project_id = d.project_id AND a.id = d.episode_id
                  AND a.ended_at IS NOT NULL)
        OR EXISTS (SELECT 1 FROM alert_delivery n
                   WHERE n.episode_id = d.episode_id AND n.channel_id = d.channel_id AND n.created_at > d.created_at)
    ))::boolean AS superseded,
    EXISTS (SELECT 1 FROM alert_delivery o
            WHERE o.episode_id = d.episode_id AND o.channel_id = d.channel_id AND o.created_at < d.created_at
              AND o.status = 'pending' AND o.last_reason = @sending::text AND o.next_attempt_at > now())::boolean AS waiting
FROM alert_delivery d
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.id = @id;

-- name: LeaseDelivery :exec
-- The delivery is not due again while it is being sent; the reason `sending` tells it apart from one that waits for a
-- retry. The lease is counted on the clock of the database, which the reads compare it with.
UPDATE alert_delivery
SET next_attempt_at = now() + make_interval(secs => @lease_seconds::double precision), last_reason = @sending::text
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: SupersedeDeliveries :exec
-- Closes the unsent breach messages of an episode that ended. One being sent keeps its outcome.
UPDATE alert_delivery SET status = 'failed', last_reason = 'superseded'
WHERE tenant_id = @tenant_id AND project_id = @project_id AND episode_id = @episode_id::text
  AND status = 'pending' AND event IN ('firing', 'repeat')
  AND NOT (last_reason = @sending::text AND next_attempt_at > now());

-- name: HoldToldChannels :many
-- The channels that got a breach message of the episode, or are getting one now; they stay until the transaction ends.
SELECT id FROM alert_channel
WHERE alert_channel.tenant_id = @tenant_id AND alert_channel.project_id = @project_id AND alert_channel.id = ANY(ARRAY(
    SELECT DISTINCT d.channel_id FROM alert_delivery d
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.episode_id = @episode_id::text
      AND d.event IN ('firing', 'repeat')
      AND (d.status = 'sent' OR (d.status = 'pending' AND d.last_reason = @sending::text AND d.next_attempt_at > now()))
))
FOR KEY SHARE;

-- name: SaveDelivery :exec
-- Only a pending delivery takes an outcome: a closed one stays as it was closed.
UPDATE alert_delivery
SET status = @status, attempts = @attempts, next_attempt_at = @next_attempt_at,
    last_status = sqlc.narg('last_status'), last_reason = @last_reason, sent_at = sqlc.narg('sent_at')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND status = 'pending';
