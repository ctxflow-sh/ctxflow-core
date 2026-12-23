-- name: ScoringSettings :one
-- What a score write or read needs from its project, and the clock of the database. Text created before text_after is past
-- the retention of the project.
SELECT store_text, (now() - make_interval(days => text_retention_days))::timestamptz AS text_after, now()::timestamptz AS now
FROM project
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LockKeys :exec
-- Advisory locks held until the transaction ends, taken in the order of the array.
SELECT pg_advisory_xact_lock(hashtextextended(k.key, 0)) FROM unnest(@keys::text[]) AS k(key);

-- name: PendingErasures :many
-- The traces among the given ones that a pending erasure request hides.
SELECT DISTINCT trace_id
FROM end_user_erasure_trace
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = ANY(@trace_ids::text[]);

-- name: ShareProject :exec
-- Held by a writer of conversation scores until it commits: an erasure request, which deletes the spans that say which
-- conversations exist, takes the row for itself and so waits for the writer or is waited for.
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id FOR SHARE;

-- name: VisibleConversations :many
-- The refs among the given ones of a conversation with a span that no pending erasure hides (span_conversation_ref_idx).
SELECT c.ref::text AS ref
FROM unnest(@refs::text[]) AS c(ref)
WHERE EXISTS (
    SELECT 1 FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.conversation_ref = c.ref AND p.received_at >= @received_from
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace h
          WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id
            AND h.trace_id = p.trace_id));

-- name: SupersedeChangedScores :exec
-- Marks as replaced the current scores that the batch changes, each entry for its own source and author: another value, or another comment when the
-- project stores text. Text past the retention counts as absent. Each entry probes score_current_uq.
UPDATE score s SET superseded_at = clock_timestamp()
FROM jsonb_to_recordset(@scores::jsonb)
    AS i(trace_id text, span_id text, item_ref text, config_id text, source text, author_key text, value_num float8,
         value_text text, comment text)
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND (s.trace_id, s.span_id, s.item_ref, s.config_id) = (i.trace_id, i.span_id, i.item_ref, i.config_id)
  AND s.source = i.source AND s.author_key = i.author_key AND s.superseded_at IS NULL
  AND (s.value_num, CASE WHEN s.created_at >= @text_after THEN s.value_text END,
       CASE WHEN @store_text::boolean AND s.created_at >= @text_after THEN s.comment END)
      IS DISTINCT FROM (i.value_num, i.value_text, i.comment);

-- name: InsertNewScores :exec
-- Inserts the entries of the batch that have no current score: the new keys and the ones just replaced.
INSERT INTO score (id, tenant_id, project_id, environment_id, config_id, trace_id, span_id, item_ref, value_num,
                   value_text, source, author_key, evaluator_run_id, comment, created_at)
SELECT i.id, @tenant_id, @project_id, @environment_id, i.config_id, i.trace_id, i.span_id, i.item_ref, i.value_num,
       i.value_text, i.source, i.author_key, sqlc.narg('evaluator_run_id'), i.comment, clock_timestamp()
FROM jsonb_to_recordset(@scores::jsonb)
    AS i(id uuid, trace_id text, span_id text, item_ref text, config_id text, source text, author_key text,
         value_num float8, value_text text, comment text)
ON CONFLICT (tenant_id, project_id, environment_id, trace_id, span_id, item_ref, config_id, source, author_key)
    WHERE superseded_at IS NULL DO NOTHING;

-- name: WrittenScores :many
-- The current score of every entry of the batch, in no order.
SELECT s.*
FROM jsonb_to_recordset(@scores::jsonb)
    AS b(trace_id text, span_id text, item_ref text, config_id text, source text, author_key text)
JOIN score s ON (s.trace_id, s.span_id, s.item_ref, s.config_id, s.source, s.author_key)
    = (b.trace_id, b.span_id, b.item_ref, b.config_id, b.source, b.author_key)
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.superseded_at IS NULL;

-- name: SupersedeChangedConversationScores :exec
-- SupersedeChangedScores for the scores of conversations. Each entry probes score_conversation_uq.
UPDATE score s SET superseded_at = clock_timestamp()
FROM jsonb_to_recordset(@scores::jsonb)
    AS i(conversation_ref text, config_id text, source text, author_key text, value_num float8, value_text text, comment text)
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = i.conversation_ref AND s.config_id = i.config_id
  AND s.source = i.source AND s.author_key = i.author_key AND s.superseded_at IS NULL
  AND (s.value_num, CASE WHEN s.created_at >= @text_after THEN s.value_text END,
       CASE WHEN @store_text::boolean AND s.created_at >= @text_after THEN s.comment END)
      IS DISTINCT FROM (i.value_num, i.value_text, i.comment);

-- name: InsertNewConversationScores :exec
-- InsertNewScores for the scores of conversations.
INSERT INTO score (id, tenant_id, project_id, environment_id, config_id, conversation_ref, value_num, value_text, source,
                   author_key, comment, created_at)
SELECT i.id, @tenant_id, @project_id, @environment_id, i.config_id, i.conversation_ref, i.value_num, i.value_text,
       i.source, i.author_key, i.comment, clock_timestamp()
FROM jsonb_to_recordset(@scores::jsonb)
    AS i(id uuid, conversation_ref text, config_id text, source text, author_key text, value_num float8, value_text text,
         comment text)
ON CONFLICT (tenant_id, project_id, environment_id, conversation_ref, config_id, source, author_key, superseded_at)
    WHERE conversation_ref IS NOT NULL DO NOTHING;

-- name: WrittenConversationScores :many
-- WrittenScores for the scores of conversations.
SELECT s.*
FROM jsonb_to_recordset(@scores::jsonb) AS b(conversation_ref text, config_id text, source text, author_key text)
JOIN score s ON (s.conversation_ref, s.config_id, s.source, s.author_key) = (b.conversation_ref, b.config_id, b.source, b.author_key)
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.superseded_at IS NULL;

-- name: ScoreByID :one
-- A current score of the environment.
SELECT *
FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
  AND superseded_at IS NULL;

-- name: DeleteCurrentScore :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND superseded_at IS NULL;

-- name: DeleteSupersededScores :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = @trace_id::text AND span_id = @span_id AND item_ref = @item_ref AND config_id = @config_id
  AND source = @source AND author_key = @author_key AND superseded_at IS NOT NULL;

-- name: DeleteSupersededConversationScores :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND conversation_ref = @conversation_ref::text AND config_id = @config_id
  AND source = @source AND author_key = @author_key AND superseded_at IS NOT NULL;

-- name: ListCurrentScoreKeys :many
-- A keyset page of the current scores, newest first, without their texts. Each field gives at most one page of its own
-- index range (score_config_created_idx) and the pages are merged, so no more rows are read than the fields times the
-- page. The position is (before_at, before_id): the first page passes the end of the window and the zero uuid.
SELECT s.id, s.created_at, s.text_bytes
FROM score_config c
CROSS JOIN LATERAL (
    SELECT sc.id, sc.created_at,
           (coalesce(octet_length(sc.value_text), 0) + coalesce(octet_length(sc.comment), 0))::int AS text_bytes
    FROM score sc
    WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
      AND sc.config_id = c.id AND sc.superseded_at IS NULL
      AND sc.created_at >= @from_time AND sc.created_at <= @before_at
      AND (sc.created_at < @before_at OR sc.id < @before_id)
      AND (sqlc.narg('source')::text IS NULL OR sc.source = sqlc.narg('source')::text)
      AND (sqlc.narg('author')::text IS NULL OR sc.author_key = sqlc.narg('author')::text)
      AND (sqlc.narg('min_value')::float8 IS NULL OR sc.value_num >= sqlc.narg('min_value')::float8)
      AND (sqlc.narg('max_value')::float8 IS NULL OR sc.value_num <= sqlc.narg('max_value')::float8)
      AND NOT (sc.source IN ('end_user', 'api') AND sc.author_key = ANY (@hidden_authors::text[]))
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace e
          WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
            AND e.trace_id = sc.trace_id)
      -- A score of a trace shows from the retention floor. One of a conversation shows while the conversation has a turn,
      -- however old the score is: with no floor and no trace pending erasure in the environment (the usual case) it
      -- always has one, and no span is read.
      -- The conversations of held are those of a user with a pending erasure: their scores show again if it is cancelled.
      AND (CASE WHEN sc.trace_id IS NOT NULL THEN sc.created_at >= @floor_time
           ELSE NOT (sc.conversation_ref = ANY (@held_conversations::text[]))
             AND ((NOT @bounded::boolean
                 AND NOT EXISTS (SELECT 1 FROM end_user_erasure_trace h
                                  WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id))
             OR EXISTS (SELECT 1 FROM span p
                         WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                           AND p.environment_id = @environment_id AND p.conversation_ref = sc.conversation_ref
                           AND p.received_at >= @floor_time
                           AND NOT EXISTS (SELECT 1 FROM end_user_erasure_trace h
                                            WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id
                                              AND h.environment_id = @environment_id AND h.trace_id = p.trace_id)))
           END)
    ORDER BY sc.created_at DESC, sc.id DESC
    LIMIT @page_limit::int
) s
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
  AND (sqlc.narg('config_id')::text IS NULL OR c.id = sqlc.narg('config_id')::text)
ORDER BY s.created_at DESC, s.id DESC
LIMIT @page_limit::int;

-- name: ListTargetScoreKeys :many
-- The same page for one trace or one conversation (the other argument is empty, and its branch is not scanned); with
-- history, of the replaced versions too. Without it a trace narrows on score_current_uq, with it on score_trace_idx.
-- A conversation narrows on score_conversation_uq.
WITH of_target AS (
  SELECT t.id FROM score t
  WHERE @trace_id::text <> ''
    AND t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
    AND t.trace_id = @trace_id::text
  UNION ALL
  SELECT c.id FROM score c
  WHERE @conversation_ref::text <> ''
    AND c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
    AND c.conversation_ref = @conversation_ref::text
)
SELECT sc.id, sc.created_at,
       (coalesce(octet_length(sc.value_text), 0) + coalesce(octet_length(sc.comment), 0))::int AS text_bytes
FROM of_target JOIN score sc ON sc.id = of_target.id
WHERE (sc.superseded_at IS NULL OR @history::boolean)
  AND sc.created_at >= @from_time AND (sc.created_at, sc.id) < (@before_at::timestamptz, @before_id::uuid)
  AND (sqlc.narg('config_id')::text IS NULL OR sc.config_id = sqlc.narg('config_id'))
  AND (sqlc.narg('source')::text IS NULL OR sc.source = sqlc.narg('source'))
  AND (sqlc.narg('author')::text IS NULL OR sc.author_key = sqlc.narg('author'))
  AND (sqlc.narg('min_value')::float8 IS NULL OR sc.value_num >= sqlc.narg('min_value'))
  AND (sqlc.narg('max_value')::float8 IS NULL OR sc.value_num <= sqlc.narg('max_value'))
  AND NOT (sc.source IN ('end_user', 'api') AND sc.author_key = ANY (@hidden_authors::text[]))
ORDER BY sc.created_at DESC, sc.id DESC
LIMIT @page_limit::int;

-- name: ScoresByID :many
-- The scores of a page, with their texts.
SELECT *
FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::uuid[])
ORDER BY created_at DESC, id DESC;

-- name: HiddenWindowConversations :many
-- The conversations whose scores the summary of a window takes away: they have no turn to show. They are looked for
-- among the ones a retention or a pending erasure can have emptied, not among all the conversations of the window: those
-- with a span below the retention floor (span_received_idx), and, with a trace pending erasure in the environment, those
-- with a current score created in the window (their spans are gone). With neither nothing is read.
WITH candidates AS (
    SELECT sc.conversation_ref AS ref FROM score sc
    WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
      AND sc.conversation_ref IS NOT NULL AND sc.superseded_at IS NULL
      AND sc.created_at >= @from_time AND sc.created_at < @to_time
      AND EXISTS (SELECT 1 FROM end_user_erasure_trace h
                   WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id)
    UNION
    SELECT o.conversation_ref FROM span o
    WHERE o.tenant_id = @tenant_id AND o.project_id = @project_id AND o.environment_id = @environment_id
      AND o.received_at < @floor_time AND o.conversation_ref IS NOT NULL
)
SELECT candidates.ref::text AS ref FROM candidates
WHERE NOT EXISTS (SELECT 1 FROM span p
                   WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                     AND p.environment_id = @environment_id AND p.conversation_ref = candidates.ref
                     AND p.received_at >= @floor_time
                     AND NOT EXISTS (SELECT 1 FROM end_user_erasure_trace h
                                      WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id
                                        AND h.environment_id = @environment_id AND h.trace_id = p.trace_id));

-- name: ScoreDays :many
-- Count and sum of the current scores per field, source and UTC day. Each field reads its own range of
-- score_config_created_idx, index only. The scores of the hidden conversations are read apart, from
-- score_conversation_uq, and taken away: the index of the range does not say the conversation of a score.
SELECT c.id AS config_id, d.source, to_char(d.day, 'YYYY-MM-DD') AS day, d.scores, d.valued, d.total
FROM score_config c
CROSS JOIN LATERAL (
    SELECT x.source, x.day, sum(x.sign)::bigint AS scores,
           coalesce(sum(x.sign) FILTER (WHERE x.value_num IS NOT NULL), 0)::bigint AS valued,
           coalesce(sum(x.sign * x.value_num), 0)::float8 AS total
    FROM (
        SELECT sc.source, (sc.created_at AT TIME ZONE 'UTC')::date AS day, sc.value_num, 1 AS sign
        FROM score sc
        WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
          AND sc.config_id = c.id AND sc.superseded_at IS NULL
          AND sc.created_at >= @from_time AND sc.created_at < @to_time
          -- A score of a trace shows from the retention floor, one of a conversation while the conversation has a turn.
          AND (sc.trace_id IS NULL OR sc.created_at >= @floor_time)
          -- No pending erasure (the usual case) folds this away, and the read stays index only: author_key is not in it.
          AND (cardinality(@hidden_authors::text[]) = 0
               OR NOT (sc.source IN ('end_user', 'api') AND sc.author_key = ANY (@hidden_authors::text[])))
          AND NOT EXISTS (
              SELECT 1 FROM end_user_erasure_trace e
              WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
                AND e.trace_id = sc.trace_id)
        UNION ALL
        SELECT g.source, (g.created_at AT TIME ZONE 'UTC')::date AS day, g.value_num, -1 AS sign
        FROM score g
        WHERE g.tenant_id = @tenant_id AND g.project_id = @project_id AND g.environment_id = @environment_id
          AND g.conversation_ref = ANY (@hidden_conversations::text[]) AND g.config_id = c.id AND g.superseded_at IS NULL
          AND g.created_at >= @from_time AND g.created_at < @to_time
          AND NOT (g.source IN ('end_user', 'api') AND g.author_key = ANY (@hidden_authors::text[]))
    ) AS x
    GROUP BY 1, 2
    HAVING sum(x.sign) > 0
) d
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
ORDER BY c.position, c.created_at, c.id, d.source, d.day;
