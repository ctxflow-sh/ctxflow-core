-- Queries of the actions readers: the destinations of one tool, the calls per end user and the tool calls list.
-- The call CTEs are the same text in every query that needs them, as in queries_omissions.sql. Every statement pins the chain key and the retention floor (`from_at` is the
-- window start raised to it, `floor_at` the floor itself, for the reads of the parents of a span).

-- name: ToolTargets :one
-- The destinations of one tool: a page of lines from an offset, most calls first. Narrow first: the traces that hold a tool
-- row of that name in the window, then only the calls of those traces.
WITH RECURSIVE cand_traces AS MATERIALIZED (
      SELECT DISTINCT span.trace_id FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND span.tool_kind IS NOT NULL
        AND (span.tool_name = CAST(@tool_name AS text) OR (CAST(@tool_name AS text) = 'unknown' AND span.tool_name IS NULL))),
    tool_rows AS (
      SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name,
             coalesce(tool_side, 'client') AS tool_side, tool_status, pair_id,
             (tool_kind = 'tool' OR (tool_kind = 'retrieval' AND tool_name IS NOT NULL AND tool_name <> 'retrieval')) AS is_tool,
             tool_remote, tool_server, tool_declared_op
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND tool_kind IS NOT NULL AND span.trace_id IN (SELECT trace_id FROM cand_traces)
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
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND span.trace_id IN (SELECT trace_id FROM cand_traces)
        AND (app_protocol IS NOT NULL OR obs_kind = 'record_write')
      ORDER BY trace_id, span_id, seq DESC),
    transport_parents AS MATERIALIZED (
      SELECT trace_id, span_id FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND llm_operation IS NOT NULL AND span.trace_id IN (SELECT trace_id FROM cand_traces)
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
      FROM (SELECT * FROM span WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND turn_kind = 'agent' AND CAST(sqlc.narg('agent') AS text) IS NOT NULL AND span.trace_id IN (SELECT trace_id FROM cand_traces)) n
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
SELECT (SELECT coalesce(json_agg(y ORDER BY y.pos), '[]'::json)::text FROM (SELECT tool_name, protocol, method, host, system, target, template_derived, calls, access, target_count, pos
FROM (
  SELECT c.tool_name AS tool_name, o.app_protocol AS protocol, o.app_operation AS method,
         (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END) AS host,
         o.app_system AS system, o.target AS target,
         coalesce(bool_or(o.app_template_derived), false) AS template_derived,
         count(*)::int AS calls,
         (CASE WHEN bool_or(o.access = 'write') THEN 'write' WHEN bool_and(o.access = 'read') THEN 'read' ELSE 'unknown' END)::text AS access,
         (count(*) OVER (PARTITION BY c.tool_name))::int AS target_count,
         row_number() OVER (PARTITION BY c.tool_name ORDER BY count(*) DESC, o.app_protocol, o.app_operation, (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END), o.target, o.app_system, coalesce(bool_or(o.app_template_derived), false)) AS pos
  FROM op_call o
  JOIN calls c ON c.trace_id = o.trace_id AND c.call_key = o.call_key AND c.tool_name = CAST(@tool_name AS text)
  WHERE o.app_protocol IS NOT NULL
  GROUP BY c.tool_name, o.app_protocol, o.app_operation, (CASE WHEN o.app_protocol = 'mcp' THEN o.app_server ELSE o.app_host END), o.app_system, o.target
) x
WHERE x.pos > @target_offset::int AND x.pos <= @target_end::int
ORDER BY pos) y) AS targets;

-- name: ActionUsers :one
-- The end users of the tool calls of a slice with their calls and failures, most calls first (keyset on calls, then user),
-- and the unattributed bucket; on the first page also the totals of the slice and its busiest tools. The logical calls are
-- built once. Narrow first: the tool rows of the window that arrived by the snapshot of the first page, in the traces of the
-- agent when one is asked for; the user marks are read only when some call names no user.
WITH RECURSIVE agent_all AS (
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
    agent_traces AS (
      SELECT DISTINCT t.trace_id FROM agent_turns t WHERE t.agent = CAST(sqlc.narg('agent') AS text)),
    tool_rows AS (
      SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name,
             coalesce(tool_side, 'client') AS tool_side, tool_status, pair_id,
             (tool_kind = 'tool' OR (tool_kind = 'retrieval' AND tool_name IS NOT NULL AND tool_name <> 'retrieval')) AS is_tool,
             tool_remote, end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND span.received_at < @as_of_before AND tool_kind IS NOT NULL AND (CAST(sqlc.narg('agent') AS text) IS NULL OR span.trace_id IN (SELECT trace_id FROM agent_traces))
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
             (array_agg(k.end_user_ref ORDER BY (k.tool_side = 'server'), k.span_id COLLATE "C") FILTER (WHERE k.end_user_ref IS NOT NULL))[1] AS own_user
      FROM keyed k
      GROUP BY k.trace_id, k.call_key
      HAVING bool_or(k.is_tool)),
    call_agent AS MATERIALIZED (
      SELECT DISTINCT ON (b.trace_id, b.call_key) b.trace_id, b.call_key, t.agent
      FROM calls_base b
      JOIN agent_turns t ON t.trace_id = b.trace_id AND t.started_at <= b.started_at
        AND t.ended_at >= coalesce(b.ended_at, b.started_at)
      ORDER BY b.trace_id, b.call_key, t.started_at DESC),
    user_spans AS MATERIALIZED (
      SELECT span.trace_id, span.span_id, span.started_at, span.ended_at, span.end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND span.end_user_ref IS NOT NULL
        AND span.seq >= (SELECT max(l.seq) FROM span l WHERE l.tenant_id = span.tenant_id AND l.project_id = span.project_id AND l.environment_id = span.environment_id AND l.trace_id = span.trace_id AND l.span_id = span.span_id)
        AND EXISTS (SELECT 1 FROM calls_base WHERE own_user IS NULL)),
    trace_users AS MATERIALIZED (
      SELECT trace_id, count(DISTINCT end_user_ref)::int AS n, min(end_user_ref) AS one FROM user_spans GROUP BY trace_id),
    calls AS (
      SELECT b.trace_id, b.call_key, b.tool_name, b.remote, b.failed, b.started_at AS started_at,
             coalesce(b.own_user, (CASE WHEN u.n = 1 THEN u.one WHEN u.n > 1 THEN (SELECT best.end_user_ref
           FROM (SELECT k.span_id, k.end_user_ref, k.started_at, k.ended_at FROM user_spans k
                 WHERE k.trace_id = b.trace_id AND k.started_at <= b.started_at AND k.ended_at >= b.ended_at
                 ORDER BY k.started_at DESC, k.ended_at, k.span_id COLLATE "C" LIMIT 1) best
           WHERE NOT EXISTS (SELECT 1 FROM user_spans outer_c WHERE outer_c.trace_id = b.trace_id AND outer_c.started_at <= b.started_at AND outer_c.ended_at >= b.ended_at
                               AND NOT (outer_c.ended_at >= best.ended_at OR outer_c.ended_at = best.started_at))
              OR (SELECT count(DISTINCT enclosing_c.end_user_ref) FROM user_spans enclosing_c
                  WHERE enclosing_c.trace_id = b.trace_id AND enclosing_c.started_at <= b.started_at AND enclosing_c.ended_at >= b.ended_at) = 1) END)) AS user_ref
      FROM calls_base b
      LEFT JOIN trace_users u ON u.trace_id = b.trace_id
      WHERE (CAST(sqlc.narg('agent') AS text) IS NULL OR EXISTS (
        SELECT 1 FROM call_agent ag WHERE ag.trace_id = b.trace_id AND ag.call_key = b.call_key AND ag.agent = CAST(sqlc.narg('agent') AS text)))),
    per_user AS (
      SELECT c.user_ref, count(*)::int AS calls, (count(*) FILTER (WHERE c.failed))::int AS failures, (count(*) FILTER (WHERE c.remote))::int AS remote_calls, max(c.started_at) AS last_call_at
      FROM calls c GROUP BY c.user_ref)
SELECT
  (SELECT coalesce(json_agg(r), '[]'::json)::text FROM (
     SELECT u.user_ref AS "userRef", u.calls AS "calls", u.failures AS "failures", u.remote_calls AS "remoteCalls", to_char(u.last_call_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "lastCallAt"
     FROM per_user u WHERE u.user_ref IS NOT NULL
       AND (CAST(sqlc.narg('after_n') AS int) IS NULL OR u.calls < CAST(sqlc.narg('after_n') AS int)
            OR (u.calls = CAST(sqlc.narg('after_n') AS int) AND u.user_ref > CAST(sqlc.narg('after_user') AS text)))
     ORDER BY u.calls DESC, u.user_ref LIMIT @row_limit::int) r) AS user_rows,
  (SELECT row_to_json(t)::text FROM (SELECT coalesce(sum(u.calls), 0)::int AS "calls", coalesce(sum(u.failures), 0)::int AS "failures", coalesce(sum(u.remote_calls), 0)::int AS "remoteCalls", to_char(max(u.last_call_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "lastCallAt" FROM per_user u WHERE u.user_ref IS NULL) t) AS unattributed,
  coalesce((SELECT row_to_json(t)::text FROM (SELECT coalesce(sum(u.calls), 0)::int AS "calls", coalesce(sum(u.failures), 0)::int AS "failures", coalesce(sum(u.remote_calls), 0)::int AS "remoteCalls", to_char(max(u.last_call_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS "lastCallAt", (count(*) FILTER (WHERE u.user_ref IS NOT NULL))::int AS "users" FROM per_user u) t WHERE @first::boolean), '')::text AS all_totals,
  coalesce((SELECT q.j FROM (SELECT coalesce(json_agg(t), '[]'::json)::text AS j FROM (
     SELECT c.tool_name AS "toolName", count(*)::int AS "calls", (count(*) FILTER (WHERE c.failed))::int AS "failures"
     FROM calls c GROUP BY c.tool_name ORDER BY count(*) DESC, c.tool_name LIMIT @top_tools::int) t) q WHERE @first::boolean), '')::text AS by_tool;

-- name: ActionArrivalHead :one
-- The latest arrival of the environment, in milliseconds (rounded up), at or after the retention floor.
SELECT coalesce(ceil(extract(epoch FROM max(received_at)) * 1000), 0)::bigint AS head FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at;

-- name: ActionCallsOfTraces :many
-- The logical calls of some traces (the traces of one page), with what each did and the user it ran for: the operation
-- spans and the user marks come from the same traces. Narrow first: the tool rows of those traces only.
WITH RECURSIVE tool_rows AS (
      SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name,
             coalesce(tool_side, 'client') AS tool_side, tool_status, pair_id,
             (tool_kind = 'tool' OR (tool_kind = 'retrieval' AND tool_name IS NOT NULL AND tool_name <> 'retrieval')) AS is_tool,
             span_ref, trace_ref, tool_remote, tool_server, tool_declared_op, end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[])) AND tool_kind IS NOT NULL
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
             (array_agg(k.span_ref ORDER BY k.started_at NULLS LAST, k.span_id))[1] AS span_ref, array_agg(k.span_id) AS span_ids, min(k.trace_ref) AS trace_ref,
             coalesce(min(k.started_at), min(k.received_at)) AS started_at, max(k.ended_at) AS ended_at,
             coalesce((array_agg(k.tool_name ORDER BY (k.tool_name = 'unknown'), (NOT k.is_tool), (k.tool_side = 'server') DESC, k.span_id))[1], 'unknown') AS tool_name,
             string_agg(DISTINCT k.tool_side, ',' ORDER BY k.tool_side) AS sides,
             (coalesce(bool_or(k.tool_remote), false) OR bool_or(k.tool_side = 'server')) AS remote,
             coalesce(bool_or(k.tool_status = 'error'), false) AS failed,
             (CASE WHEN bool_or(k.tool_status = 'error') THEN 'error' WHEN bool_or(k.tool_status = 'ok' OR (k.tool_status = 'unset' AND k.ended_at IS NOT NULL)) THEN 'ok' ELSE max(k.tool_status) END) AS status,
             (array_agg(k.end_user_ref ORDER BY (k.tool_side = 'server'), k.span_id COLLATE "C") FILTER (WHERE k.end_user_ref IS NOT NULL))[1] AS own_user,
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
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[]))
        AND (app_protocol IS NOT NULL OR obs_kind = 'record_write')
      ORDER BY trace_id, span_id, seq DESC),
    transport_parents AS MATERIALIZED (
      SELECT trace_id, span_id FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[])) AND llm_operation IS NOT NULL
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
    user_spans AS MATERIALIZED (
      SELECT span.trace_id, span.span_id, span.started_at, span.ended_at, span.end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[])) AND span.end_user_ref IS NOT NULL
        AND span.seq >= (SELECT max(l.seq) FROM span l WHERE l.tenant_id = span.tenant_id AND l.project_id = span.project_id AND l.environment_id = span.environment_id AND l.trace_id = span.trace_id AND l.span_id = span.span_id)
        AND EXISTS (SELECT 1 FROM calls_base WHERE own_user IS NULL)),
    trace_users AS MATERIALIZED (
      SELECT trace_id, count(DISTINCT end_user_ref)::int AS n, min(end_user_ref) AS one FROM user_spans GROUP BY trace_id),
    final_calls AS (
      SELECT b.trace_id, b.call_key, b.span_ref, b.span_ids, b.trace_ref, b.started_at::text AS started_at_text, b.tool_name, b.sides, b.remote,
             b.status, b.duration_ms,
             (CASE WHEN a.writes THEN 'write'
                   WHEN a.writes IS NULL THEN (CASE WHEN b.declared_op IS NULL THEN 'unknown' WHEN b.declared_op = 'read' THEN 'read' ELSE 'write' END)
                   WHEN a.all_read THEN 'read' ELSE 'unknown' END) AS access,
             coalesce(b.own_user, (CASE WHEN u.n = 1 THEN u.one WHEN u.n > 1 THEN (SELECT best.end_user_ref
           FROM (SELECT k.span_id, k.end_user_ref, k.started_at, k.ended_at FROM user_spans k
                 WHERE k.trace_id = b.trace_id AND k.started_at <= b.started_at AND k.ended_at >= b.ended_at
                 ORDER BY k.started_at DESC, k.ended_at, k.span_id COLLATE "C" LIMIT 1) best
           WHERE NOT EXISTS (SELECT 1 FROM user_spans outer_c WHERE outer_c.trace_id = b.trace_id AND outer_c.started_at <= b.started_at AND outer_c.ended_at >= b.ended_at
                               AND NOT (outer_c.ended_at >= best.ended_at OR outer_c.ended_at = best.started_at))
              OR (SELECT count(DISTINCT enclosing_c.end_user_ref) FROM user_spans enclosing_c
                  WHERE enclosing_c.trace_id = b.trace_id AND enclosing_c.started_at <= b.started_at AND enclosing_c.ended_at >= b.ended_at) = 1) END)) AS user_ref
      FROM calls_base b
      LEFT JOIN call_access a ON a.trace_id = b.trace_id AND a.call_key = b.call_key
      LEFT JOIN trace_users u ON u.trace_id = b.trace_id)
SELECT row_to_json(f)::text AS call FROM final_calls f;

-- name: ActionCallUsers :many
-- The user of each logical call of some traces, by the span ids of its rows.
WITH RECURSIVE tool_rows AS (
      SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name,
             coalesce(tool_side, 'client') AS tool_side, tool_status, pair_id,
             (tool_kind = 'tool' OR (tool_kind = 'retrieval' AND tool_name IS NOT NULL AND tool_name <> 'retrieval')) AS is_tool,
             span_ref, trace_ref, tool_remote, end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[])) AND tool_kind IS NOT NULL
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
             (array_agg(k.span_ref ORDER BY k.started_at NULLS LAST, k.span_id))[1] AS span_ref, array_agg(k.span_id) AS span_ids, min(k.trace_ref) AS trace_ref,
             coalesce(min(k.started_at), min(k.received_at)) AS started_at, max(k.ended_at) AS ended_at,
             coalesce((array_agg(k.tool_name ORDER BY (k.tool_name = 'unknown'), (NOT k.is_tool), (k.tool_side = 'server') DESC, k.span_id))[1], 'unknown') AS tool_name,
             string_agg(DISTINCT k.tool_side, ',' ORDER BY k.tool_side) AS sides,
             (coalesce(bool_or(k.tool_remote), false) OR bool_or(k.tool_side = 'server')) AS remote,
             coalesce(bool_or(k.tool_status = 'error'), false) AS failed,
             (CASE WHEN bool_or(k.tool_status = 'error') THEN 'error' WHEN bool_or(k.tool_status = 'ok' OR (k.tool_status = 'unset' AND k.ended_at IS NOT NULL)) THEN 'ok' ELSE max(k.tool_status) END) AS status,
             (array_agg(k.end_user_ref ORDER BY (k.tool_side = 'server'), k.span_id COLLATE "C") FILTER (WHERE k.end_user_ref IS NOT NULL))[1] AS own_user,
             (greatest(0, extract(epoch FROM (max(k.ended_at) - min(k.started_at))) * 1000))::float8 AS duration_ms
      FROM keyed k
      GROUP BY k.trace_id, k.call_key
      HAVING bool_or(k.is_tool)),
    user_spans AS MATERIALIZED (
      SELECT span.trace_id, span.span_id, span.started_at, span.ended_at, span.end_user_ref
      FROM span
      WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @floor_at AND span.trace_id = ANY(CAST(@trace_ids AS text[])) AND span.end_user_ref IS NOT NULL
        AND span.seq >= (SELECT max(l.seq) FROM span l WHERE l.tenant_id = span.tenant_id AND l.project_id = span.project_id AND l.environment_id = span.environment_id AND l.trace_id = span.trace_id AND l.span_id = span.span_id)
        AND EXISTS (SELECT 1 FROM calls_base WHERE own_user IS NULL)),
    trace_users AS MATERIALIZED (
      SELECT trace_id, count(DISTINCT end_user_ref)::int AS n, min(end_user_ref) AS one FROM user_spans GROUP BY trace_id),
    final_calls AS (
      SELECT b.trace_id, b.span_ids, coalesce(b.own_user, (CASE WHEN u.n = 1 THEN u.one WHEN u.n > 1 THEN (SELECT best.end_user_ref
           FROM (SELECT k.span_id, k.end_user_ref, k.started_at, k.ended_at FROM user_spans k
                 WHERE k.trace_id = b.trace_id AND k.started_at <= b.started_at AND k.ended_at >= b.ended_at
                 ORDER BY k.started_at DESC, k.ended_at, k.span_id COLLATE "C" LIMIT 1) best
           WHERE NOT EXISTS (SELECT 1 FROM user_spans outer_c WHERE outer_c.trace_id = b.trace_id AND outer_c.started_at <= b.started_at AND outer_c.ended_at >= b.ended_at
                               AND NOT (outer_c.ended_at >= best.ended_at OR outer_c.ended_at = best.started_at))
              OR (SELECT count(DISTINCT enclosing_c.end_user_ref) FROM user_spans enclosing_c
                  WHERE enclosing_c.trace_id = b.trace_id AND enclosing_c.started_at <= b.started_at AND enclosing_c.ended_at >= b.ended_at) = 1) END)) AS user_ref
      FROM calls_base b
      LEFT JOIN trace_users u ON u.trace_id = b.trace_id)
SELECT row_to_json(f)::text AS call FROM final_calls f;

-- name: ActionHeads :many
-- The head rows of the calls of a slice, newest first (keyset on the arrival, then the span ref), at most row_limit: the
-- tool rows of the window that are the latest version of their span and not the server or transport row of a call that a
-- client row holds, and, with an agent, run inside a turn of it. Narrow first: the window index in order, then the exact
-- tests per row. With a user only the traces that name it are read; trace_ids and the arrival bounds narrow the read of
-- the agent walk. The turns of the agent test are those of the traces the read is narrowed to.
WITH RECURSIVE agent_all AS (
      SELECT DISTINCT ON (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) n.*
      FROM (SELECT * FROM span WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND turn_kind = 'agent' AND CAST(sqlc.narg('agent') AS text) IS NOT NULL AND span.trace_id IN (SELECT m.trace_id FROM span m WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id AND m.received_at >= @from_at AND m.received_at < @to_at AND (CAST(sqlc.narg('trace_ids') AS text[]) IS NULL OR m.trace_id = ANY(CAST(sqlc.narg('trace_ids') AS text[]))) AND (CAST(sqlc.narg('user') AS text) IS NULL OR m.trace_id IN (SELECT u.trace_id FROM span u WHERE u.tenant_id = @tenant_id AND u.project_id = @project_id AND u.environment_id = @environment_id AND u.received_at >= @from_at AND u.received_at < @to_at AND u.end_user_ref = CAST(sqlc.narg('user') AS text))))) n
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
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor_at
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_t_roots AS (SELECT DISTINCT id FROM sub_t WHERE state = 1),
    agent_turns AS MATERIALIZED (
      SELECT coalesce(t.agent_name, t.agent_key) AS agent, t.trace_id, t.started_at, t.ended_at
      FROM agent_all t WHERE t.turn_kind = 'agent' AND NOT EXISTS (SELECT 1 FROM sub_t_roots r WHERE r.id = t.id))
SELECT s.trace_id, s.span_id, s.span_ref, s.seq, s.received_at::text AS received_at
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @from_at AND s.received_at < @to_at
  AND (CAST(sqlc.narg('recv_ge') AS text) IS NULL OR s.received_at >= CAST(sqlc.narg('recv_ge') AS timestamptz))
  AND (CAST(sqlc.narg('recv_lt') AS text) IS NULL OR s.received_at < CAST(sqlc.narg('recv_lt') AS timestamptz))
  AND (CAST(sqlc.narg('trace_ids') AS text[]) IS NULL OR s.trace_id = ANY(CAST(sqlc.narg('trace_ids') AS text[])))
  AND (CAST(sqlc.narg('user') AS text) IS NULL OR s.trace_id IN (
        SELECT m.trace_id FROM span m WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id AND m.received_at >= @from_at AND m.received_at < @to_at
          AND m.end_user_ref = CAST(sqlc.narg('user') AS text)))
  AND s.tool_kind IS NOT NULL AND (s.tool_kind = 'tool' OR (s.tool_kind = 'retrieval' AND s.tool_name IS NOT NULL AND s.tool_name <> 'retrieval'))
        AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.trace_id = s.trace_id AND l.span_id = s.span_id AND l.seq > s.seq)
        AND (CAST(sqlc.narg('after_time') AS text) IS NULL OR (s.received_at, s.span_ref) < (CAST(sqlc.narg('after_time') AS timestamptz), CAST(sqlc.narg('after_ref') AS text)))
        AND CASE WHEN NOT (coalesce(s.tool_side, 'client') = 'server' OR (coalesce(s.tool_name, 'unknown') = 'unknown' AND s.parent_span_id IS NOT NULL)) THEN true
        ELSE NOT EXISTS (
          SELECT 1 FROM (
            SELECT DISTINCT ON (n.span_id) n.span_id, coalesce(n.tool_side, 'client') AS tool_side, n.tool_name, n.pair_id, n.parent_span_id, n.started_at, n.ended_at
            FROM (SELECT * FROM span c WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id AND c.trace_id = s.trace_id AND c.received_at >= @floor_at AND c.tool_kind IS NOT NULL) n
            ORDER BY n.span_id, n.seq DESC) c
          WHERE c.span_id <> s.span_id
            AND ((coalesce(s.tool_side, 'client') = 'server' AND c.tool_side = 'client'
                  AND ((s.pair_id IS NOT NULL AND c.pair_id = s.pair_id)
                    OR (s.pair_id IS NULL AND (c.tool_side = 'client' AND c.pair_id IS NULL AND c.span_id <> s.span_id
                         AND (c.span_id = s.parent_span_id
                           OR (coalesce(c.tool_name, 'unknown') = coalesce(s.tool_name, 'unknown')
                               AND c.started_at <= s.started_at AND c.ended_at >= s.ended_at))))))
              OR (coalesce(s.tool_side, 'client') = 'client' AND coalesce(s.tool_name, 'unknown') = 'unknown'
                  AND coalesce(c.tool_side, 'client') = 'client' AND c.span_id = s.parent_span_id AND c.span_id <> s.span_id)))
      END
        AND (CAST(sqlc.narg('agent') AS text) IS NULL OR (
          SELECT t.agent FROM agent_turns t
          WHERE t.trace_id = s.trace_id AND t.started_at <= s.started_at AND t.ended_at >= s.ended_at
          ORDER BY t.started_at DESC LIMIT 1) = CAST(sqlc.narg('agent') AS text))
ORDER BY s.received_at DESC, s.span_ref DESC
LIMIT @row_limit::int;

-- name: ActionHeadsNewest :many
-- ActionHeads over the newest scan_rows activity rows of the window (at or before the cursor time): a page of a common
-- agent is there, in a few milliseconds.
WITH RECURSIVE src AS MATERIALIZED (
  SELECT trace_id, span_id, parent_span_id, span_ref, seq, received_at, started_at, ended_at, tool_kind, tool_name, tool_side, pair_id
  FROM span
  WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at
    AND (span.turn_kind = 'agent' OR span.llm_operation IS NOT NULL OR span.tool_name IS NOT NULL OR span.tool_kind IS NOT NULL)
    AND (CAST(sqlc.narg('at_or_before') AS text) IS NULL OR span.received_at <= CAST(sqlc.narg('at_or_before') AS timestamptz))
  ORDER BY span.received_at DESC, span.span_ref DESC
  LIMIT @scan_rows::int),
    agent_all AS (
      SELECT DISTINCT ON (n.trace_id, n.span_id) n.id, n.trace_id, n.span_id, n.parent_span_id, n.turn_kind, n.agent_name, n.agent_key, n.started_at, n.ended_at
      FROM (SELECT id, trace_id, span_id, parent_span_id, turn_kind, agent_name, agent_key, started_at, ended_at, seq
            FROM span WHERE span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @from_at AND span.received_at < @to_at AND turn_kind = 'agent' AND CAST(sqlc.narg('agent') AS text) IS NOT NULL AND span.trace_id IN (SELECT trace_id FROM src)) n
      ORDER BY n.trace_id, n.span_id, n.seq DESC),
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
      AND p.trace_id = u.trace_id AND p.span_id = u.next AND p.received_at >= @floor_at
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_t_roots AS (SELECT DISTINCT id FROM sub_t WHERE state = 1),
    agent_turns AS MATERIALIZED (
      SELECT coalesce(t.agent_name, t.agent_key) AS agent, t.trace_id, t.started_at, t.ended_at
      FROM agent_all t WHERE t.turn_kind = 'agent' AND NOT EXISTS (SELECT 1 FROM sub_t_roots r WHERE r.id = t.id))
SELECT s.trace_id, s.span_id, s.span_ref, s.seq, s.received_at::text AS received_at
FROM src s
WHERE s.tool_kind IS NOT NULL AND (s.tool_kind = 'tool' OR (s.tool_kind = 'retrieval' AND s.tool_name IS NOT NULL AND s.tool_name <> 'retrieval'))
        AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.trace_id = s.trace_id AND l.span_id = s.span_id AND l.seq > s.seq)
        AND (CAST(sqlc.narg('after_time') AS text) IS NULL OR (s.received_at, s.span_ref) < (CAST(sqlc.narg('after_time') AS timestamptz), CAST(sqlc.narg('after_ref') AS text)))
        AND CASE WHEN NOT (coalesce(s.tool_side, 'client') = 'server' OR (coalesce(s.tool_name, 'unknown') = 'unknown' AND s.parent_span_id IS NOT NULL)) THEN true
        ELSE NOT EXISTS (
          SELECT 1 FROM (
            SELECT DISTINCT ON (n.span_id) n.span_id, coalesce(n.tool_side, 'client') AS tool_side, n.tool_name, n.pair_id, n.parent_span_id, n.started_at, n.ended_at
            FROM (SELECT * FROM span c WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id AND c.trace_id = s.trace_id AND c.received_at >= @floor_at AND c.tool_kind IS NOT NULL) n
            ORDER BY n.span_id, n.seq DESC) c
          WHERE c.span_id <> s.span_id
            AND ((coalesce(s.tool_side, 'client') = 'server' AND c.tool_side = 'client'
                  AND ((s.pair_id IS NOT NULL AND c.pair_id = s.pair_id)
                    OR (s.pair_id IS NULL AND (c.tool_side = 'client' AND c.pair_id IS NULL AND c.span_id <> s.span_id
                         AND (c.span_id = s.parent_span_id
                           OR (coalesce(c.tool_name, 'unknown') = coalesce(s.tool_name, 'unknown')
                               AND c.started_at <= s.started_at AND c.ended_at >= s.ended_at))))))
              OR (coalesce(s.tool_side, 'client') = 'client' AND coalesce(s.tool_name, 'unknown') = 'unknown'
                  AND coalesce(c.tool_side, 'client') = 'client' AND c.span_id = s.parent_span_id AND c.span_id <> s.span_id)))
      END
        AND (CAST(sqlc.narg('agent') AS text) IS NULL OR (
          SELECT t.agent FROM agent_turns t
          WHERE t.trace_id = s.trace_id AND t.started_at <= s.started_at AND t.ended_at >= s.ended_at
          ORDER BY t.started_at DESC LIMIT 1) = CAST(sqlc.narg('agent') AS text))
ORDER BY s.received_at DESC, s.span_ref DESC
LIMIT @row_limit::int;

-- name: ActionAgentCandidates :many
-- Step two of the agent read: the newest tool rows of the window in a trace with an agent span of that agent that
-- contains them in time (a superset of the exact test), at most batch rows (and the ties of the last), below the bounds.
SELECT s.trace_id, s.received_at::text AS received_at
FROM span s
JOIN (SELECT DISTINCT m.trace_id, m.started_at, m.ended_at FROM span m
      WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id AND m.received_at >= @from_at AND m.received_at < @to_at
        AND m.turn_kind = 'agent' AND coalesce(m.agent_name, m.agent_key) = @agent::text) t
  ON t.trace_id = s.trace_id AND t.started_at <= s.started_at AND t.ended_at >= s.ended_at
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @from_at AND s.received_at < @to_at
  AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  AND s.tool_kind IS NOT NULL
  AND (CAST(sqlc.narg('bound_le') AS text) IS NULL OR s.received_at <= CAST(sqlc.narg('bound_le') AS timestamptz))
  AND (CAST(sqlc.narg('bound_lt') AS text) IS NULL OR s.received_at < CAST(sqlc.narg('bound_lt') AS timestamptz))
ORDER BY s.received_at DESC
FETCH FIRST (@batch::int) ROWS WITH TIES;

-- name: ActionConversationTitles :many
-- The title each of these conversations declared, from its newest version (highest seq) that declares one, as the
-- conversations screen takes it; a conversation that declared none has no row.
SELECT k.key::text AS conversation_key, t.title::text AS title
FROM unnest(@conversation_keys::text[]) AS k(key)
CROSS JOIN LATERAL (
  SELECT s.conversation_title AS title FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @floor_at AND s.conversation_key = k.key AND s.conversation_title IS NOT NULL
  ORDER BY s.seq DESC, s.id DESC
  LIMIT 1) t;
