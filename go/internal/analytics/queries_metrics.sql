-- Queries of the metrics reader.

-- name: MetricSums :one
-- Retrievals with ids, tool calls linked and turns rebuilt of an environment over the turns of a window, from span (see
-- the window turn set of the turn readers for the turn definition). Retrievals with ids counts retrieval calls (a client
-- and server pair once) with an identified item; tool calls linked counts server-seen tool calls whose turn names a
-- conversation and a user on its activity spans; turns rebuilt counts agent turns with no remote client call lacking a
-- server twin and no unverifiable item. `act` is the agent and tool spans of the window, latest version each (from_at is
-- already raised to the retention floor; the walks up the parent chain read the floor too). Tool calls linked takes
-- conversation and user from `act`, and from the trace's other activity spans only when `act` says nothing. With an
-- agent, only the traces that hold a turn span of it (that is no sub-agent) are read.
WITH RECURSIVE cand AS MATERIALIZED (
  SELECT m.trace_id, m.span_id, m.parent_span_id FROM span m
  WHERE sqlc.narg('agent')::text IS NOT NULL
    AND m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
    AND m.received_at >= @from_at AND m.received_at < @to_at AND m.received_at >= @floor
    AND m.turn_kind = 'agent' AND coalesce(m.agent_name, m.agent_key) = sqlc.narg('agent')::text),
cand_up(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM cand_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.received_at >= @floor AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
cand_sub AS (SELECT DISTINCT trace_id, span_id FROM cand_up WHERE state = 1),
agent_traces AS (
  SELECT c.trace_id FROM cand c
  WHERE NOT EXISTS (SELECT 1 FROM cand_sub r WHERE r.trace_id = c.trace_id AND r.span_id = c.span_id)
  GROUP BY c.trace_id),
act AS MATERIALIZED (
  SELECT DISTINCT ON (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind, s.tool_name,
         s.tool_kind, s.agent_name, s.agent_key, s.ended_at, s.tool_side, s.tool_remote, s.pair_id,
         s.conversation_key, s.end_user_ref
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.received_at >= @from_at AND s.received_at < @to_at AND s.received_at >= @floor
    AND (sqlc.narg('agent')::text IS NULL OR s.trace_id IN (SELECT t.trace_id FROM agent_traces t))
    AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
    AND (s.turn_kind = 'agent' OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  ORDER BY s.trace_id, s.span_id, s.seq DESC),
act_up(trace_id, span_id, next, state, depth) AS (
  SELECT a.trace_id, a.span_id, a.parent_span_id, 0, 0 FROM act a WHERE a.turn_kind = 'agent' AND a.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM act_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.received_at >= @floor AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
act_sub AS (SELECT DISTINCT trace_id, span_id FROM act_up WHERE state = 1),
agent_turn AS (
  SELECT a.trace_id, a.span_id AS turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) AS agent
  FROM act a
  LEFT JOIN act p ON p.trace_id = a.trace_id AND p.span_id = a.parent_span_id
  WHERE a.turn_kind = 'agent' AND p.span_id IS NULL
    AND NOT EXISTS (SELECT 1 FROM act_sub r WHERE r.trace_id = a.trace_id AND r.span_id = a.span_id)),
turns AS MATERIALIZED (
  SELECT x.*, count(*) OVER (PARTITION BY x.trace_id) AS n FROM (
    SELECT t.trace_id, t.turn_span, t.started_at, t.agent FROM agent_turn t
    UNION ALL
    SELECT a.trace_id, NULL::text, min(a.started_at), NULL::text
    FROM act a GROUP BY a.trace_id
    HAVING NOT EXISTS (SELECT 1 FROM agent_turn t WHERE t.trace_id = a.trace_id)) x),
-- A call goes to the turn that started last before it (else the latest turn). A trace with one turn needs no choice, so
-- only the traces with several turns sort.
raw_calls AS (
  SELECT a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at AS ended_at,
         coalesce(a.tool_kind, 'tool') AS kind, coalesce(a.tool_name, 'unknown') AS name,
         coalesce(a.tool_side, 'client') AS side, coalesce(a.tool_remote, false) AS remote, a.pair_id,
         t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool' OR (coalesce(a.tool_kind, 'tool') = 'retrieval' AND a.tool_name IS NOT NULL AND a.tool_name <> 'retrieval')) AS is_tool
  FROM act a JOIN turns t ON t.trace_id = a.trace_id
  WHERE (a.tool_name IS NOT NULL OR a.tool_kind IS NOT NULL) AND t.n = 1
  UNION ALL
  (SELECT DISTINCT ON (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at AS ended_at,
         coalesce(a.tool_kind, 'tool') AS kind, coalesce(a.tool_name, 'unknown') AS name,
         coalesce(a.tool_side, 'client') AS side, coalesce(a.tool_remote, false) AS remote, a.pair_id,
         t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool' OR (coalesce(a.tool_kind, 'tool') = 'retrieval' AND a.tool_name IS NOT NULL AND a.tool_name <> 'retrieval')) AS is_tool
  FROM act a JOIN turns t ON t.trace_id = a.trace_id
  WHERE (a.tool_name IS NOT NULL OR a.tool_kind IS NOT NULL) AND t.n > 1
  ORDER BY a.id, (t.turn_span IS NOT NULL AND t.started_at <= a.started_at) DESC, t.started_at DESC NULLS LAST)),
-- The call pairing rule: the client row each server row, transport row and pair partner is part of.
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
  SELECT t.trace_id, t.span_id, h.span_id AS client_span_id, h.pair_id AS host_pair_id, t.pair_id AS pair_id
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
calls AS MATERIALIZED (
  SELECT c.id, c.trace_id, c.turn_span, coalesce(c.turn_span, '') AS tk, c.agent, c.kind, c.side, c.remote, c.is_tool,
         (CASE WHEN w.client_span_id IS NOT NULL
                    THEN coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
               WHEN c.pair_id IS NOT NULL THEN 'pair:' || c.pair_id
               ELSE 'call:' || c.span_id END) AS lkey
  FROM raw_calls c LEFT JOIN pair_twin w ON w.trace_id = c.trace_id AND w.span_id = c.span_id),
glob AS MATERIALIZED (
  SELECT c.trace_id, c.tk, c.lkey, c.agent, bool_or(c.side = 'server') AS has_server,
         bool_or(c.kind = 'retrieval') AS in_retrieval, bool_or(c.is_tool) AS has_tool
  FROM calls c GROUP BY c.trace_id, c.tk, c.lkey, c.agent),
-- What the agent and tool spans already say about the conversation and the user of a trace.
trace_flags AS MATERIALIZED (
  SELECT a.trace_id, bool_or(a.conversation_key IS NOT NULL) AS has_conv, bool_or(a.end_user_ref IS NOT NULL) AS has_user
  FROM act a GROUP BY a.trace_id),
conv_flagged AS MATERIALIZED (SELECT f.trace_id FROM trace_flags f WHERE f.has_conv),
user_flagged AS MATERIALIZED (SELECT f.trace_id FROM trace_flags f WHERE f.has_user),
conv_extra AS MATERIALIZED (
  SELECT DISTINCT f.trace_id FROM span f
  WHERE f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id AND f.received_at >= @from_at AND f.received_at < @to_at AND f.conversation_key IS NOT NULL
    AND (f.turn_kind = 'agent' OR f.llm_operation IS NOT NULL OR f.tool_name IS NOT NULL OR f.tool_kind IS NOT NULL)
    AND f.trace_id IN (SELECT t.trace_id FROM trace_flags t)
    AND f.trace_id NOT IN (SELECT x.trace_id FROM conv_flagged x)
    AND f.seq >= (SELECT max(l.seq) FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
      AND l.trace_id = f.trace_id AND l.span_id = f.span_id
      AND l.received_at >= @from_at AND l.received_at < @to_at
      AND (l.turn_kind = 'agent' OR l.llm_operation IS NOT NULL OR l.tool_name IS NOT NULL OR l.tool_kind IS NOT NULL))),
user_extra AS MATERIALIZED (
  SELECT DISTINCT f.trace_id FROM span f
  WHERE f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id AND f.received_at >= @from_at AND f.received_at < @to_at AND f.end_user_ref IS NOT NULL
    AND (f.turn_kind = 'agent' OR f.llm_operation IS NOT NULL OR f.tool_name IS NOT NULL OR f.tool_kind IS NOT NULL)
    AND f.trace_id IN (SELECT t.trace_id FROM trace_flags t)
    AND f.trace_id NOT IN (SELECT x.trace_id FROM user_flagged x)
    AND f.seq >= (SELECT max(l.seq) FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
      AND l.trace_id = f.trace_id AND l.span_id = f.span_id
      AND l.received_at >= @from_at AND l.received_at < @to_at
      AND (l.turn_kind = 'agent' OR l.llm_operation IS NOT NULL OR l.tool_name IS NOT NULL OR l.tool_kind IS NOT NULL))),
retrievals_with_ids AS (
  SELECT count(*) AS d,
         (SELECT count(*) FROM (
            SELECT DISTINCT c.trace_id, c.tk, c.lkey
            FROM calls c JOIN glob g ON g.trace_id = c.trace_id AND g.tk = c.tk AND g.lkey = c.lkey
            WHERE g.in_retrieval AND (sqlc.narg('agent')::text IS NULL OR g.agent = sqlc.narg('agent')::text)
              AND (SELECT 1 FROM span_document d WHERE d.span_id = c.id AND d.identified AND NOT d.dropped LIMIT 1) IS NOT NULL) y) AS n
  FROM glob g WHERE g.in_retrieval AND (sqlc.narg('agent')::text IS NULL OR g.agent = sqlc.narg('agent')::text)),
tool_calls_linked AS (
  SELECT count(*) AS d,
         count(*) FILTER (WHERE (f.has_conv OR g.trace_id IN (SELECT e.trace_id FROM conv_extra e))
                            AND (f.has_user OR g.trace_id IN (SELECT e.trace_id FROM user_extra e))) AS n
  FROM glob g JOIN trace_flags f ON f.trace_id = g.trace_id
  WHERE g.has_server AND g.has_tool AND (sqlc.narg('agent')::text IS NULL OR g.agent = sqlc.narg('agent')::text)),
-- Turns with an item that cannot be verified: found once from the calls, then joined.
unverified AS (
  SELECT DISTINCT c.trace_id, c.turn_span
  FROM calls c JOIN span_document d ON d.span_id = c.id
  WHERE c.turn_span IS NOT NULL AND NOT d.verifiable AND NOT d.dropped),
unlinked AS (
  SELECT DISTINCT c.trace_id, c.turn_span
  FROM calls c JOIN glob g ON g.trace_id = c.trace_id AND g.tk = c.tk AND g.lkey = c.lkey
  WHERE c.turn_span IS NOT NULL AND c.side = 'client' AND c.remote AND NOT g.has_server),
turns_rebuilt AS (
  SELECT (l.trace_id IS NULL AND u.trace_id IS NULL) AS ok
  FROM agent_turn t
  LEFT JOIN unlinked l ON l.trace_id = t.trace_id AND l.turn_span = t.turn_span
  LEFT JOIN unverified u ON u.trace_id = t.trace_id AND u.turn_span = t.turn_span
  WHERE sqlc.narg('agent')::text IS NULL OR t.agent = sqlc.narg('agent')::text)
SELECT coalesce((SELECT n FROM retrievals_with_ids), 0)::bigint AS retrievals_with_ids_n, coalesce((SELECT d FROM retrievals_with_ids), 0)::bigint AS retrievals_with_ids_d,
       coalesce((SELECT n FROM tool_calls_linked), 0)::bigint AS tool_calls_linked_n, coalesce((SELECT d FROM tool_calls_linked), 0)::bigint AS tool_calls_linked_d,
       (SELECT count(*) FILTER (WHERE ok) FROM turns_rebuilt)::bigint AS turns_rebuilt_n, (SELECT count(*) FROM turns_rebuilt)::bigint AS turns_rebuilt_d;
