-- Queries of the omissions readers: omission counts and candidates, and the per-tool stats.
-- The window CTEs and the call CTEs are the same text in every query that needs them. from_at is the start of the window
-- raised to the retention floor; floor is the retention floor itself (the sub-agent walk reads the parents of a span).

-- name: OmissionSliceCounts :many
-- The omissions per kind (high confidence) over the turns of a window and an optional agent, in SQL. Narrow first: the
-- activity spans of the window, then the turns and calls built over them. stale_context is not here. Every kind has a
-- total row (`is_total`) and, with `bucket_seconds` above 0, one per bucket of the time the turn or call was received
-- (`bucket` is its start in epoch seconds).
WITH RECURSIVE agent_m AS MATERIALIZED (
  SELECT m.id, m.trace_id, m.parent_span_id FROM span m
  WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id AND m.received_at >= @from_at AND m.received_at < @to_at
    AND m.turn_kind = 'agent' AND CAST(sqlc.narg('agent') AS text) IS NOT NULL AND coalesce(m.agent_name, m.agent_key) = CAST(sqlc.narg('agent') AS text)),
sub_m(id, trace_id, next, state, depth) AS (
  SELECT x.id, x.trace_id, x.parent_span_id, 0, 0 FROM (SELECT id, trace_id, parent_span_id FROM agent_m) x WHERE x.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.id, u.trace_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1
              WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_m u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_m_roots AS (SELECT DISTINCT id FROM sub_m WHERE state = 1),
agent_traces AS (
  SELECT m.trace_id FROM agent_m m WHERE NOT EXISTS (SELECT 1 FROM sub_m_roots r WHERE r.id = m.id) GROUP BY m.trace_id),
act AS MATERIALIZED (
  SELECT DISTINCT ON (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status, s.received_at
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.received_at >= @from_at AND s.received_at < @to_at
    AND (CAST(sqlc.narg('agent') AS text) IS NULL OR s.trace_id IN (SELECT a.trace_id FROM agent_traces a))
    AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  ORDER BY s.trace_id, s.span_id, s.seq DESC),
sub_a(id, trace_id, next, state, depth) AS (
  SELECT x.id, x.trace_id, x.parent_span_id, 0, 0 FROM (SELECT id, trace_id, parent_span_id FROM act WHERE turn_kind = 'agent') x WHERE x.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.id, u.trace_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1
              WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_a u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_a_roots AS (SELECT DISTINCT id FROM sub_a WHERE state = 1),
agent_turn AS (
  SELECT a.trace_id, a.span_id AS turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) AS agent,
         false AS trace_turn, a.span_id AS ref_span, a.agent_name, a.received_at
  FROM act a
  LEFT JOIN act p ON p.trace_id = a.trace_id AND p.span_id = a.parent_span_id
                 AND (p.turn_kind = 'agent' OR p.tool_name IS NOT NULL OR p.tool_kind IS NOT NULL)
  WHERE a.turn_kind = 'agent' AND p.span_id IS NULL AND NOT EXISTS (SELECT 1 FROM sub_a_roots r WHERE r.id = a.id)),
turns AS MATERIALIZED (
  SELECT * FROM agent_turn
  UNION ALL
  SELECT a.trace_id, NULL::text, min(a.started_at), NULL::text, true,
         (array_agg(a.span_id ORDER BY (a.parent_span_id IS NOT NULL), a.started_at NULLS LAST, a.span_id))[1],
         NULL::text, min(a.received_at)
  FROM act a GROUP BY a.trace_id
  HAVING NOT EXISTS (SELECT 1 FROM agent_turn t WHERE t.trace_id = a.trace_id)),
raw_calls AS (
  SELECT DISTINCT ON (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at AS ended_at,
         coalesce(a.tool_kind, 'tool') AS kind, coalesce(a.tool_name, 'unknown') AS name,
         coalesce(a.tool_side, 'client') AS side, coalesce(a.tool_remote, false) AS remote, a.pair_id,
         coalesce(a.tool_status, a.status) AS status, t.turn_span, t.agent, a.received_at,
         (coalesce(a.tool_kind, 'tool') = 'tool' OR (coalesce(a.tool_kind, 'tool') = 'retrieval' AND a.tool_name IS NOT NULL AND a.tool_name <> 'retrieval')) AS is_tool
  FROM act a JOIN turns t ON t.trace_id = a.trace_id
  WHERE a.tool_name IS NOT NULL OR a.tool_kind IS NOT NULL
  ORDER BY a.id, (t.turn_span IS NOT NULL AND t.started_at <= a.started_at) DESC, t.started_at DESC NULLS LAST),
pair_twin_raw AS MATERIALIZED (
      SELECT DISTINCT ON (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id AS client_span_id
      FROM raw_calls s
      JOIN raw_calls c ON c.trace_id = s.trace_id AND (c.side = 'client' AND c.pair_id IS NULL AND c.span_id <> s.span_id
        AND (c.span_id = s.parent_span_id
          OR (coalesce(c.name, 'unknown') = coalesce(s.name, 'unknown')
            AND c.started_at <= s.started_at AND c.ended_at >= s.ended_at)))
      WHERE s.side = 'server' AND s.pair_id IS NULL
      ORDER BY s.trace_id, s.span_id, (c.span_id = s.parent_span_id) DESC, c.started_at DESC NULLS LAST, c.span_id),
    pair_twin_transport AS MATERIALIZED (
      SELECT t.trace_id, t.span_id, h.span_id AS client_span_id, h.pair_id AS host_pair_id,
             t.pair_id AS pair_id
      FROM raw_calls t JOIN raw_calls h ON h.trace_id = t.trace_id AND (coalesce(t.side, 'client') = 'client'
        AND coalesce(t.name, 'unknown') = 'unknown'
        AND coalesce(h.side, 'client') = 'client'
        AND h.span_id = t.parent_span_id
        AND h.span_id <> t.span_id)),
    pair_twin_partner AS MATERIALIZED (
      SELECT DISTINCT ON (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      FROM pair_twin_transport t
      JOIN raw_calls p ON p.trace_id = t.trace_id AND p.pair_id = t.pair_id AND p.span_id <> t.span_id
      WHERE t.pair_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM pair_twin_transport x WHERE x.trace_id = p.trace_id AND x.span_id = p.span_id)
      ORDER BY p.trace_id, p.span_id, t.span_id),
    pair_twin AS MATERIALIZED (
      SELECT r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) AS client_span_id,
             CASE WHEN t.client_span_id IS NOT NULL THEN t.host_pair_id END AS host_pair_id
      FROM pair_twin_raw r LEFT JOIN pair_twin_transport t ON t.trace_id = r.trace_id AND t.span_id = r.client_span_id
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM pair_twin_transport
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM pair_twin_partner),
keyed_calls AS (
  SELECT c.*,
         (CASE WHEN w.client_span_id IS NOT NULL
                    THEN coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
                   WHEN c.pair_id IS NOT NULL THEN 'pair:' || c.pair_id
                   ELSE 'call:' || c.span_id END) AS lkey
  FROM raw_calls c LEFT JOIN pair_twin w ON w.trace_id = c.trace_id AND w.span_id = c.span_id),
calls AS MATERIALIZED (
  SELECT c.*, bool_or(c.side = 'server') OVER (PARTITION BY c.trace_id, c.turn_span, c.lkey) AS has_server_twin
  FROM keyed_calls c),
trace_facts AS MATERIALIZED (
  SELECT a.trace_id, min(a.conversation_key) AS conv, bool_or(a.end_user_ref IS NOT NULL) AS has_user
  FROM act a GROUP BY a.trace_id),
tstat AS (
  SELECT t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
         coalesce(bool_or(c.kind = 'retrieval'), false) AS has_retrieval,
         coalesce(bool_or(c.is_tool), false) AS has_action,
         coalesce(bool_or(c.side = 'client'), false) AS has_client,
         coalesce(bool_or(c.side = 'client' AND c.remote AND NOT c.has_server_twin), false) AS has_unlinked,
         coalesce(bool_or(c.status = 'error'), false) AS has_failed,
         f.conv, f.conv IS NOT NULL AS has_conversation, f.has_user, t.received_at
  FROM turns t
  LEFT JOIN calls c ON c.trace_id = t.trace_id AND c.turn_span IS NOT DISTINCT FROM t.turn_span
  JOIN trace_facts f ON f.trace_id = t.trace_id
  GROUP BY t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
           f.conv, f.has_user, t.received_at),
failed AS (
  SELECT bool_or(c.is_tool) AS tool, min(c.received_at) AS received_at
  FROM calls c WHERE (CAST(sqlc.narg('agent') AS text) IS NULL OR c.agent = CAST(sqlc.narg('agent') AS text))
  GROUP BY c.trace_id, c.turn_span, c.lkey HAVING bool_or(c.status = 'error')),
found AS (
  SELECT 'no_retrieval' AS kind, t.received_at FROM tstat t
  WHERE (NOT t.has_retrieval AND NOT t.has_unlinked
        AND (NOT t.trace_turn OR t.has_client)
        AND (t.agent IS NULL OR t.agent IN (SELECT r.agent FROM tstat r WHERE r.has_retrieval AND r.agent IS NOT NULL))) AND NOT t.has_action AND (CAST(sqlc.narg('agent') AS text) IS NULL OR t.agent = CAST(sqlc.narg('agent') AS text))
  UNION ALL SELECT CASE WHEN f.tool THEN 'tool_failed' ELSE 'retrieval_failed' END, f.received_at FROM failed f),
bucketed AS (
  SELECT f.kind, CASE WHEN @bucket_seconds::bigint > 0 THEN (floor(extract(epoch from f.received_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text END AS bucket FROM found f)
SELECT CAST(k.kind AS text) AS kind, (grouping(b.bucket) = 1)::boolean AS is_total,
       coalesce(b.bucket, '')::text AS bucket, count(b.kind) AS n
FROM (VALUES ('no_retrieval'), ('tool_failed'), ('retrieval_failed')) AS k(kind)
LEFT JOIN bucketed b ON b.kind = k.kind
GROUP BY GROUPING SETS ((k.kind), (k.kind, b.bucket));

-- name: OmissionCandidates :many
-- The candidate turns of one slice of the list: the turns of the given traces that may hold an omission of a wanted
-- kind (a superset: the labelled turn decides), newest first, one batch. dated picks the slice by start time (lo, hi)
-- or the turns with no start time; ks_dated and ks_undated are the keyset of the dated and the undated stage.
WITH RECURSIVE act AS MATERIALIZED (
  SELECT DISTINCT ON (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status, s.received_at
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.received_at >= @from_at AND s.received_at < @to_at
    AND s.trace_id = ANY(ARRAY(SELECT jsonb_array_elements_text(@traces::jsonb)))
    AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  ORDER BY s.trace_id, s.span_id, s.seq DESC),
sub_a(id, trace_id, next, state, depth) AS (
  SELECT x.id, x.trace_id, x.parent_span_id, 0, 0 FROM (SELECT id, trace_id, parent_span_id FROM act WHERE turn_kind = 'agent') x WHERE x.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.id, u.trace_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1
              WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_a u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_a_roots AS (SELECT DISTINCT id FROM sub_a WHERE state = 1),
agent_turn AS (
  SELECT a.trace_id, a.span_id AS turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) AS agent,
         false AS trace_turn, a.span_id AS ref_span, a.agent_name, a.received_at
  FROM act a
  LEFT JOIN act p ON p.trace_id = a.trace_id AND p.span_id = a.parent_span_id
                 AND (p.turn_kind = 'agent' OR p.tool_name IS NOT NULL OR p.tool_kind IS NOT NULL)
  WHERE a.turn_kind = 'agent' AND p.span_id IS NULL AND NOT EXISTS (SELECT 1 FROM sub_a_roots r WHERE r.id = a.id)),
turns AS MATERIALIZED (
  SELECT * FROM agent_turn
  UNION ALL
  SELECT a.trace_id, NULL::text, min(a.started_at), NULL::text, true,
         (array_agg(a.span_id ORDER BY (a.parent_span_id IS NOT NULL), a.started_at NULLS LAST, a.span_id))[1],
         NULL::text, min(a.received_at)
  FROM act a GROUP BY a.trace_id
  HAVING NOT EXISTS (SELECT 1 FROM agent_turn t WHERE t.trace_id = a.trace_id)),
raw_calls AS (
  SELECT DISTINCT ON (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at AS ended_at,
         coalesce(a.tool_kind, 'tool') AS kind, coalesce(a.tool_name, 'unknown') AS name,
         coalesce(a.tool_side, 'client') AS side, coalesce(a.tool_remote, false) AS remote, a.pair_id,
         coalesce(a.tool_status, a.status) AS status, t.turn_span, t.agent, a.received_at,
         (coalesce(a.tool_kind, 'tool') = 'tool' OR (coalesce(a.tool_kind, 'tool') = 'retrieval' AND a.tool_name IS NOT NULL AND a.tool_name <> 'retrieval')) AS is_tool
  FROM act a JOIN turns t ON t.trace_id = a.trace_id
  WHERE a.tool_name IS NOT NULL OR a.tool_kind IS NOT NULL
  ORDER BY a.id, (t.turn_span IS NOT NULL AND t.started_at <= a.started_at) DESC, t.started_at DESC NULLS LAST),
pair_twin_raw AS MATERIALIZED (
      SELECT DISTINCT ON (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id AS client_span_id
      FROM raw_calls s
      JOIN raw_calls c ON c.trace_id = s.trace_id AND (c.side = 'client' AND c.pair_id IS NULL AND c.span_id <> s.span_id
        AND (c.span_id = s.parent_span_id
          OR (coalesce(c.name, 'unknown') = coalesce(s.name, 'unknown')
            AND c.started_at <= s.started_at AND c.ended_at >= s.ended_at)))
      WHERE s.side = 'server' AND s.pair_id IS NULL
      ORDER BY s.trace_id, s.span_id, (c.span_id = s.parent_span_id) DESC, c.started_at DESC NULLS LAST, c.span_id),
    pair_twin_transport AS MATERIALIZED (
      SELECT t.trace_id, t.span_id, h.span_id AS client_span_id, h.pair_id AS host_pair_id,
             t.pair_id AS pair_id
      FROM raw_calls t JOIN raw_calls h ON h.trace_id = t.trace_id AND (coalesce(t.side, 'client') = 'client'
        AND coalesce(t.name, 'unknown') = 'unknown'
        AND coalesce(h.side, 'client') = 'client'
        AND h.span_id = t.parent_span_id
        AND h.span_id <> t.span_id)),
    pair_twin_partner AS MATERIALIZED (
      SELECT DISTINCT ON (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      FROM pair_twin_transport t
      JOIN raw_calls p ON p.trace_id = t.trace_id AND p.pair_id = t.pair_id AND p.span_id <> t.span_id
      WHERE t.pair_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM pair_twin_transport x WHERE x.trace_id = p.trace_id AND x.span_id = p.span_id)
      ORDER BY p.trace_id, p.span_id, t.span_id),
    pair_twin AS MATERIALIZED (
      SELECT r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) AS client_span_id,
             CASE WHEN t.client_span_id IS NOT NULL THEN t.host_pair_id END AS host_pair_id
      FROM pair_twin_raw r LEFT JOIN pair_twin_transport t ON t.trace_id = r.trace_id AND t.span_id = r.client_span_id
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM pair_twin_transport
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM pair_twin_partner),
keyed_calls AS (
  SELECT c.*,
         (CASE WHEN w.client_span_id IS NOT NULL
                    THEN coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
                   WHEN c.pair_id IS NOT NULL THEN 'pair:' || c.pair_id
                   ELSE 'call:' || c.span_id END) AS lkey
  FROM raw_calls c LEFT JOIN pair_twin w ON w.trace_id = c.trace_id AND w.span_id = c.span_id),
calls AS MATERIALIZED (
  SELECT c.*, bool_or(c.side = 'server') OVER (PARTITION BY c.trace_id, c.turn_span, c.lkey) AS has_server_twin
  FROM keyed_calls c),
trace_facts AS MATERIALIZED (
  SELECT a.trace_id, min(a.conversation_key) AS conv, bool_or(a.end_user_ref IS NOT NULL) AS has_user
  FROM act a GROUP BY a.trace_id),
tstat AS (
  SELECT t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
         coalesce(bool_or(c.kind = 'retrieval'), false) AS has_retrieval,
         coalesce(bool_or(c.is_tool), false) AS has_action,
         coalesce(bool_or(c.side = 'client'), false) AS has_client,
         coalesce(bool_or(c.side = 'client' AND c.remote AND NOT c.has_server_twin), false) AS has_unlinked,
         coalesce(bool_or(c.status = 'error'), false) AS has_failed,
         f.conv, f.conv IS NOT NULL AS has_conversation, f.has_user, t.received_at
  FROM turns t
  LEFT JOIN calls c ON c.trace_id = t.trace_id AND c.turn_span IS NOT DISTINCT FROM t.turn_span
  JOIN trace_facts f ON f.trace_id = t.trace_id
  GROUP BY t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
           f.conv, f.has_user, t.received_at)
SELECT t.trace_id::text AS trace_id, coalesce(t.turn_span, '')::text AS turn_span, (t.turn_span IS NOT NULL)::bool AS has_turn_span,
       coalesce(t.started_at::text, '')::text AS at, (t.started_at IS NOT NULL)::bool AS has_start FROM tstat t
WHERE ((@want_no_retrieval::bool AND (NOT t.has_retrieval AND NOT t.has_unlinked
        AND (NOT t.trace_turn OR t.has_client))) OR (@want_failed::bool AND t.has_failed) OR (@want_stale::bool AND t.has_retrieval))
  AND (CAST(sqlc.narg('agent') AS text) IS NULL OR t.agent = CAST(sqlc.narg('agent') AS text))
  AND ((@dated::bool AND t.started_at >= CAST(@slice_lo::text AS timestamptz) AND t.started_at < CAST(@slice_hi::text AS timestamptz))
       OR (NOT @dated::bool AND t.started_at IS NULL))
  AND (NOT @ks_undated::bool
       OR (t.trace_id, coalesce(t.turn_span, '')) < (@ks_trace::text, @ks_turn::text)
       OR (NOT @ks_strict::bool AND (t.trace_id, coalesce(t.turn_span, '')) = (@ks_trace::text, @ks_turn::text)))
  AND (NOT @ks_dated::bool
       OR (t.started_at, t.trace_id, coalesce(t.turn_span, '')) < (CAST(@ks_at::text AS timestamptz), @ks_trace::text, @ks_turn::text)
       OR (NOT @ks_strict::bool AND (t.started_at, t.trace_id, coalesce(t.turn_span, '')) = (CAST(@ks_at::text AS timestamptz), @ks_trace::text, @ks_turn::text)))
ORDER BY t.started_at DESC NULLS LAST, t.trace_id DESC, coalesce(t.turn_span, '') DESC
LIMIT 100;

-- name: OmissionSliceTraces :many
-- The traces that have an activity span in the slice (by start time, or with none), inside the window.
SELECT DISTINCT s.trace_id::text AS trace_id FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @from_at AND s.received_at < @to_at
  AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  AND ((@dated::bool AND s.started_at >= CAST(@slice_lo::text AS timestamptz) AND s.started_at < CAST(@slice_hi::text AS timestamptz))
       OR (NOT @dated::bool AND s.started_at IS NULL));

-- name: OmissionStartBounds :one
-- The first and last start time (as text) of the activity spans of the window.
SELECT coalesce(min(s.started_at)::text, '')::text AS lo, coalesce(max(s.started_at)::text, '')::text AS hi, (min(s.started_at) IS NOT NULL)::bool AS has_start FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @from_at AND s.received_at < @to_at
  AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL);

-- name: OmissionSliceEnd :one
-- The end of the first slice: just after the cursor time (or the last start), a microsecond on.
SELECT (CAST(@at::text AS timestamptz) + interval '1 microsecond')::text AS hi;

-- name: OmissionSliceBelowFloor :one
-- Whether the slice end is at or before the lower bound of the window.
SELECT (CAST(@hi::text AS timestamptz) <= CAST(@lo::text AS timestamptz))::bool AS done;

-- name: OmissionSliceStart :one
-- The start of a slice that is width seconds wide and ends at hi.
SELECT (CAST(@hi::text AS timestamptz) - interval '1 second' * @width::float8)::text AS lo;

-- name: OmissionSubjectHashes :many
-- The md5 of each subject: the order of the omissions inside a turn, and the cursor.
SELECT x.subject::text AS subject, md5(x.subject)::text AS hash FROM unnest(@subjects::text[]) AS x(subject);

-- name: ToolStats :one
-- Per tool, in a window and for an optional agent: the logical calls (a client and server pair counts once) with what
-- they did, failures and durations, and the first destinations of each tool. One statement: the calls are built once.
WITH RECURSIVE tool_rows AS (
      SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name,
             coalesce(tool_side, 'client') AS tool_side, tool_status, pair_id,
             (tool_kind = 'tool' OR (tool_kind = 'retrieval' AND tool_name IS NOT NULL AND tool_name <> 'retrieval')) AS is_tool,
             tool_remote, tool_server, tool_declared_op
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND tool_kind IS NOT NULL
      ORDER BY trace_id, span_id, seq DESC),
    twin_raw AS MATERIALIZED (
      SELECT DISTINCT ON (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id AS client_span_id
      FROM tool_rows s
      JOIN tool_rows c ON c.trace_id = s.trace_id AND (c.tool_side = 'client' AND c.pair_id IS NULL AND c.span_id <> s.span_id
        AND (c.span_id = s.parent_span_id
          OR (coalesce(c.tool_name, 'unknown') = coalesce(s.tool_name, 'unknown')
            AND c.started_at <= s.started_at AND c.ended_at >= s.ended_at)))
      WHERE s.tool_side = 'server' AND s.pair_id IS NULL
      ORDER BY s.trace_id, s.span_id, (c.span_id = s.parent_span_id) DESC, c.started_at DESC NULLS LAST, c.span_id),
    twin_transport AS MATERIALIZED (
      SELECT t.trace_id, t.span_id, h.span_id AS client_span_id, h.pair_id AS host_pair_id,
             t.pair_id AS pair_id
      FROM tool_rows t JOIN tool_rows h ON h.trace_id = t.trace_id AND (coalesce(t.tool_side, 'client') = 'client'
        AND coalesce(t.tool_name, 'unknown') = 'unknown'
        AND coalesce(h.tool_side, 'client') = 'client'
        AND h.span_id = t.parent_span_id
        AND h.span_id <> t.span_id)),
    twin_partner AS MATERIALIZED (
      SELECT DISTINCT ON (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      FROM twin_transport t
      JOIN tool_rows p ON p.trace_id = t.trace_id AND p.pair_id = t.pair_id AND p.span_id <> t.span_id
      WHERE t.pair_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM twin_transport x WHERE x.trace_id = p.trace_id AND x.span_id = p.span_id)
      ORDER BY p.trace_id, p.span_id, t.span_id),
    twin AS MATERIALIZED (
      SELECT r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) AS client_span_id,
             CASE WHEN t.client_span_id IS NOT NULL THEN t.host_pair_id END AS host_pair_id
      FROM twin_raw r LEFT JOIN twin_transport t ON t.trace_id = r.trace_id AND t.span_id = r.client_span_id
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM twin_transport
      UNION ALL
      SELECT trace_id, span_id, client_span_id, host_pair_id FROM twin_partner),
    keyed AS (
      SELECT r.*, (CASE WHEN t.client_span_id IS NOT NULL
                    THEN coalesce('pair:' || t.host_pair_id, 'span:' || t.client_span_id)
                   WHEN r.pair_id IS NOT NULL THEN 'pair:' || r.pair_id
                   ELSE 'span:' || r.span_id END) AS call_key
      FROM tool_rows r
      LEFT JOIN twin t ON t.trace_id = r.trace_id AND t.span_id = r.span_id),
    calls_base AS (
      SELECT k.trace_id, k.call_key,
             coalesce(min(k.started_at), min(k.received_at)) AS started_at, max(k.ended_at) AS ended_at,
             coalesce((array_agg(k.tool_name ORDER BY (k.tool_name = 'unknown'), (NOT k.is_tool), (k.tool_side = 'server') DESC, k.span_id))[1], 'unknown') AS tool_name,
             (coalesce(bool_or(k.tool_remote), false) OR bool_or(k.tool_side = 'server')) AS remote,
             coalesce(bool_or(k.tool_status = 'error'), false) AS failed,
             (array_agg(k.tool_declared_op) FILTER (WHERE k.tool_declared_op IS NOT NULL))[1] AS declared_op,
             (greatest(0, extract(epoch FROM (max(k.ended_at) - min(k.started_at))) * 1000))::float8 AS duration_ms
      FROM keyed k
      GROUP BY k.trace_id, k.call_key
      HAVING bool_or(k.is_tool)),
    ops AS (
      SELECT DISTINCT ON (trace_id, span_id)
             trace_id, span_id, parent_span_id, started_at, ended_at, app_protocol, app_operation, app_host,
             app_server, app_system, app_target, app_target_template, app_template_derived,
             app_access, app_side, pair_id, app_protocol_call, tool_side, obs_kind
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at
        AND (app_protocol IS NOT NULL OR obs_kind = 'record_write')
      ORDER BY trace_id, span_id, seq DESC),
    transport_parents AS MATERIALIZED (
      SELECT trace_id, span_id FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND llm_operation IS NOT NULL
      UNION ALL
      SELECT trace_id, span_id FROM tool_rows
      WHERE (tool_side = 'client' AND tool_server IS NOT NULL)
      UNION ALL
      SELECT trace_id, span_id FROM ops WHERE (app_protocol = 'mcp' AND app_side = 'client')),
    op_child AS (
      SELECT o.trace_id, o.span_id, o.started_at, o.ended_at, o.app_protocol,
             o.app_operation, o.app_host, o.app_server, o.app_system, o.app_template_derived,
             coalesce(o.app_target_template, o.app_target) AS target,
             (CASE WHEN o.obs_kind = 'record_write' THEN 'write' ELSE coalesce(o.app_access, 'unknown') END) AS access
      FROM ops o
      LEFT JOIN transport_parents p ON p.trace_id = o.trace_id
        AND p.span_id = o.parent_span_id AND o.app_protocol = 'http'
      WHERE (o.app_protocol IS NOT NULL OR o.obs_kind = 'record_write')
        AND NOT coalesce(o.app_protocol_call, false)
        AND (o.pair_id IS NULL OR o.app_side IS DISTINCT FROM 'server')
        AND o.tool_side IS DISTINCT FROM 'server'
        AND p.span_id IS NULL),
    op_call AS (
      SELECT DISTINCT ON (c.trace_id, c.span_id) c.*, k.call_key
      FROM op_child c
      JOIN keyed k ON k.trace_id = c.trace_id AND k.span_id <> c.span_id
        AND k.started_at <= c.started_at AND k.ended_at >= c.ended_at
      ORDER BY c.trace_id, c.span_id, k.started_at DESC, k.span_id),
    call_access AS (
      SELECT trace_id, call_key, bool_or(access = 'write') AS writes,
             bool_and(access = 'read') AS all_read
      FROM op_call GROUP BY trace_id, call_key),
    agent_all AS (
      SELECT DISTINCT ON (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) n.*
      FROM (SELECT * FROM span WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND turn_kind = 'agent' AND CAST(sqlc.narg('agent') AS text) IS NOT NULL) n
      ORDER BY n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id, n.seq DESC),
    sub_t(id, trace_id, next, state, depth) AS (
  SELECT x.id, x.trace_id, x.parent_span_id, 0, 0 FROM (SELECT id, trace_id, parent_span_id FROM agent_all) x WHERE x.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.id, u.trace_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1
              WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_t u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_t_roots AS (SELECT DISTINCT id FROM sub_t WHERE state = 1),
    agent_turns AS MATERIALIZED (
      SELECT coalesce(t.agent_name, t.agent_key) AS agent, t.trace_id, t.started_at, t.ended_at
      FROM agent_all t WHERE t.turn_kind = 'agent' AND NOT EXISTS (SELECT 1 FROM sub_t_roots r WHERE r.id = t.id)),
    call_agent AS MATERIALIZED (
      SELECT DISTINCT ON (b.trace_id, b.call_key) b.trace_id, b.call_key, t.agent
      FROM calls_base b
      JOIN agent_turns t ON t.trace_id = b.trace_id AND t.started_at <= b.started_at
        AND t.ended_at >= coalesce(b.ended_at, b.started_at)
      ORDER BY b.trace_id, b.call_key, t.started_at DESC),
    calls AS (
      SELECT b.trace_id, b.call_key, b.tool_name, b.failed, b.duration_ms,
             (CASE WHEN a.writes THEN 'write'
                   WHEN a.writes IS NULL THEN (CASE WHEN b.declared_op IS NULL THEN 'unknown' WHEN b.declared_op = 'read' THEN 'read' ELSE 'write' END)
                   WHEN a.all_read THEN 'read' ELSE 'unknown' END) AS access
      FROM calls_base b
      LEFT JOIN call_access a ON a.trace_id = b.trace_id AND a.call_key = b.call_key
      WHERE (CAST(sqlc.narg('agent') AS text) IS NULL OR EXISTS (
        SELECT 1 FROM call_agent ag WHERE ag.trace_id = b.trace_id AND ag.call_key = b.call_key AND ag.agent = CAST(sqlc.narg('agent') AS text))))
SELECT
  (SELECT coalesce(json_agg(t ORDER BY t.calls DESC, t.tool_name), '[]'::json)::text FROM (
     SELECT tool_name,
            count(*)::int AS calls,
            (count(*) FILTER (WHERE failed))::int AS failures,
            (count(*) FILTER (WHERE access = 'read'))::int AS reads,
            (count(*) FILTER (WHERE access = 'write'))::int AS writes,
            (count(*) FILTER (WHERE access = 'unknown'))::int AS unknown,
            percentile_cont(0.5) WITHIN GROUP (ORDER BY duration_ms) AS median_ms,
            percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms) AS p95_ms,
            (count(*) OVER ())::int AS tool_count
     FROM calls
     GROUP BY tool_name
     ORDER BY calls DESC, tool_name
     LIMIT @max_tools::int OFFSET @tool_offset::int) t) AS tools,
  (SELECT coalesce(json_agg(x ORDER BY x.tool_name, x.pos), '[]'::json)::text
   FROM (select tool_name, protocol, method, host, system, target, template_derived, calls, access, target_count, pos
       from (
         select c.tool_name as tool_name, o.app_protocol as protocol, o.app_operation as method, (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END) as host,
                o.app_system as system, o.target as target,
                coalesce(bool_or(o.app_template_derived), false) as template_derived,
                count(*)::int as calls,
                case when bool_or(o.access = 'write') then 'write'
                     when bool_and(o.access = 'read') then 'read' else 'unknown' end as access,
                (count(*) over (partition by c.tool_name))::int as target_count,
                row_number() over (partition by c.tool_name order by count(*) desc, o.app_protocol, o.app_operation, (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END), o.target, o.app_system, coalesce(bool_or(o.app_template_derived), false)) as pos
         from op_call o
         join calls c on c.trace_id = o.trace_id and c.call_key = o.call_key
         where o.app_protocol is not null
         group by c.tool_name, o.app_protocol, o.app_operation, (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END), o.app_system, o.target
       ) x
       where pos > 0 and pos <= @max_targets::int) x) AS targets;
