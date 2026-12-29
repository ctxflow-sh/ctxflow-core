-- name: LatestTraceScores :many
-- The newest current scores of each of some traces (score_current_uq narrows to them), at most max_rows of each, and of
-- those only the ones before the text they hold reaches max_text_bytes; found counts them before that cut. answers_only
-- keeps those of the whole answer: of the trace, or of the span of one of the turns of turn_refs (trace id-span id).
SELECT sqlc.embed(score), sized.found
FROM unnest(@trace_ids::text[]) AS w(trace_id)
CROSS JOIN LATERAL (
    SELECT n.id, count(*) OVER () AS found,
           sum(n.text_bytes) OVER (ORDER BY n.created_at DESC, n.id DESC) - n.text_bytes AS bytes_before
    FROM (
        SELECT sc.id, sc.created_at, coalesce(octet_length(sc.comment), 0) + coalesce(octet_length(sc.value_text), 0) AS text_bytes
        FROM score sc
        WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
          AND sc.trace_id = w.trace_id AND sc.superseded_at IS NULL AND sc.created_at >= @created_floor
          AND NOT (sc.source IN ('end_user', 'api') AND sc.author_key = ANY (@hidden_authors::text[]))
          AND (NOT @answers_only::boolean OR (sc.item_ref = ''
               AND (sc.span_id = '' OR sc.trace_id || '-' || sc.span_id = ANY (@turn_refs::text[]))))
          AND (sqlc.narg(by_person)::text IS NULL OR (sc.source = 'human' AND sc.author_key = sqlc.narg(by_person)::text))
        ORDER BY sc.created_at DESC, sc.id DESC
        LIMIT @max_rows::int
    ) AS n
) AS sized
JOIN score ON score.id = sized.id
WHERE sized.bytes_before < @max_text_bytes::bigint
ORDER BY score.trace_id, score.created_at DESC, score.id DESC;

-- name: AnswerScoreValues :many
-- The current scores of each of some traces (score_current_uq narrows to them), without their texts: those of the
-- whole answer and those of its steps and items (of_step). A score of the span of a turn of turn_refs (trace id-span id)
-- is of the whole answer. judge names the evaluator of a judge score. The caller
-- names and orders them by field, so the fields are not joined here.
SELECT w.trace_id::text AS trace_id, sc.config_id, sc.source, sc.value_num, sc.judge, sc.of_step
FROM unnest(@trace_ids::text[]) AS w(trace_id)
CROSS JOIN LATERAL (
    SELECT s.config_id, s.source, s.value_num,
           (CASE WHEN s.source = 'judge' THEN s.author_key ELSE '' END)::text AS judge,
           (s.item_ref <> '' OR (s.span_id <> '' AND s.trace_id || '-' || s.span_id <> ALL (coalesce(@turn_refs::text[], '{}'))))::boolean AS of_step
    FROM score s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
      AND s.trace_id = w.trace_id AND s.superseded_at IS NULL
      AND s.created_at >= @created_floor
      AND NOT (s.source IN ('end_user', 'api') AND s.author_key = ANY (@hidden_authors::text[]))
    OFFSET 0
) AS sc;

-- name: MatchingScoreTraces :many
-- The trace id of each current score of a field that passes the filter, among the traces given or all of them, at most
-- max_rows (0: no bound). Served by score_config_created_idx (all the traces) or score_current_uq (the ones given).
SELECT sc.trace_id::text AS trace_id
FROM score sc
WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
  AND sc.config_id = @config_id AND sc.superseded_at IS NULL AND sc.trace_id IS NOT NULL
  AND sc.created_at >= @created_floor
  -- No pending erasure (the usual case) folds this away, and the read stays index only: author_key is not in it.
  AND (cardinality(@hidden_authors::text[]) = 0
       OR NOT (sc.source IN ('end_user', 'api') AND sc.author_key = ANY (@hidden_authors::text[])))
  AND (sqlc.narg('source')::text IS NULL OR sc.source = sqlc.narg('source')::text)
  AND (sqlc.narg('min_value')::float8 IS NULL OR sc.value_num >= sqlc.narg('min_value')::float8)
  AND (sqlc.narg('max_value')::float8 IS NULL OR sc.value_num <= sqlc.narg('max_value')::float8)
  AND (sqlc.narg('among_traces')::text[] IS NULL OR sc.trace_id = ANY(sqlc.narg('among_traces')::text[]))
  AND NOT EXISTS (
      SELECT 1 FROM end_user_erasure_trace e
      WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
        AND e.trace_id = sc.trace_id)
LIMIT NULLIF(@max_rows::int, 0);

-- name: MemberNames :many
-- The names of the members of the organization among the users given.
SELECT u.id, u.name
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.organization_id = @tenant_id AND m.user_id = ANY(@user_ids::text[]);
