-- name: AppCallGroups :many
-- The groups of app traffic of the window, most calls first. Narrow first: the operation spans of the window
-- (span_operation_received_idx) without a busy trace (span_activity_received_idx), their latest version, the step and
-- probes on the rows left (span_identity_idx), and only then the groups.
WITH busy AS MATERIALIZED (
    SELECT DISTINCT b.trace_id FROM span b
    WHERE b.tenant_id = @tenant_id AND b.project_id = @project_id AND b.environment_id = @environment_id
      AND b.received_at >= @window_from AND b.received_at < @window_to AND b.received_at >= @received_floor
      AND (b.turn_kind = 'agent' OR b.llm_operation IS NOT NULL OR b.tool_name IS NOT NULL OR b.tool_kind IS NOT NULL)),
  ids AS MATERIALIZED (
    SELECT DISTINCT ON (s.trace_id, s.span_id) s.id FROM span s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
      AND s.received_at >= @window_from AND s.received_at < @window_to AND s.received_at >= @received_floor
      AND s.app_protocol IN ('http', 'db', 'mcp')
      AND NOT EXISTS (SELECT 1 FROM busy b WHERE b.trace_id = s.trace_id)
    ORDER BY s.trace_id, s.span_id, s.seq DESC),
  f AS (
    SELECT a.service_name, a.app_protocol, a.app_host, a.app_server, a.app_target_template, a.app_template_derived,
      a.app_access, a.app_status, a.started_at, a.ended_at
    FROM ids JOIN span a ON a.id = ids.id
      AND a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id
    WHERE (a.pair_id IS NULL OR a.app_side IS DISTINCT FROM 'server')
      AND NOT EXISTS (SELECT 1 FROM span x WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id
        AND x.environment_id = @environment_id AND x.trace_id = a.trace_id AND x.received_at >= @received_floor
        AND x.step_name IS NOT NULL AND (x.step_kind IS NULL OR x.step_kind = 'generic'))
      AND NOT (a.app_protocol = 'http' AND EXISTS (SELECT 1 FROM span x WHERE x.tenant_id = @tenant_id
        AND x.project_id = @project_id AND x.environment_id = @environment_id AND x.trace_id = a.trace_id
        AND x.span_id = a.parent_span_id AND x.received_at >= @received_floor
        AND (x.llm_operation IS NOT NULL OR (x.tool_side = 'client' AND x.tool_server IS NOT NULL)
          OR (x.app_protocol = 'mcp' AND x.app_side = 'client')))))
SELECT to_jsonb(g)::jsonb AS body FROM (
  SELECT f.service_name AS service_name, f.app_protocol AS protocol,
    (CASE WHEN f.app_protocol = 'mcp' THEN COALESCE(f.app_server, f.app_host) ELSE f.app_host END) AS host,
    f.app_target_template AS target_template,
    COALESCE(bool_or(f.app_template_derived), false) AS template_derived,
    count(*)::int AS calls,
    (count(*) FILTER (WHERE f.app_access = 'read'))::int AS reads,
    (count(*) FILTER (WHERE f.app_access = 'write'))::int AS writes,
    (count(*) FILTER (WHERE f.app_access = 'unknown'))::int AS unknown,
    (count(*) FILTER (WHERE f.app_status = 'error'))::int AS errors,
    percentile_cont(0.5) WITHIN GROUP (ORDER BY greatest(0, extract(epoch FROM (f.ended_at - f.started_at)) * 1000)) AS median_ms,
    percentile_cont(0.95) WITHIN GROUP (ORDER BY greatest(0, extract(epoch FROM (f.ended_at - f.started_at)) * 1000)) AS p95_ms,
    to_char(max(f.started_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS last_at,
    (count(*) OVER ())::int AS group_count
  FROM f
  GROUP BY 1, 2, 3, 4
  ORDER BY calls DESC, 1, 2, 3, 4
  LIMIT @row_limit::bigint OFFSET @row_offset::bigint) g;

-- name: AppCallPage :many
-- One page of the calls of a group, newest arrival first (span_operation_received_idx range), each the latest version
-- of its span among the rows of the group; the per-row tests of app traffic probe span_identity_idx.
SELECT s.id::bigint AS id, s.trace_id::text AS trace_id,
  (to_char(s.received_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS.US') || '+00')::text AS received_text
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.received_at >= @window_from AND s.received_at < @window_to AND s.received_at >= @received_floor
  AND s.app_protocol = @protocol::text
  AND (@has_service::boolean AND s.service_name = @service::text OR NOT @has_service::boolean AND s.service_name IS NULL)
  AND (@has_host::boolean AND (CASE WHEN s.app_protocol = 'mcp' THEN COALESCE(s.app_server, s.app_host) ELSE s.app_host END) = @host::text
    OR NOT @has_host::boolean AND (CASE WHEN s.app_protocol = 'mcp' THEN COALESCE(s.app_server, s.app_host) ELSE s.app_host END) IS NULL)
  AND (@has_template::boolean AND s.app_target_template = @template::text
    OR NOT @has_template::boolean AND s.app_target_template IS NULL)
  AND (NOT @has_after::boolean OR (s.received_at, s.id) < (@after_time::timestamptz, @after_id::bigint))
  AND NOT EXISTS (SELECT 1 FROM span y
    WHERE y.tenant_id = @tenant_id AND y.project_id = @project_id AND y.environment_id = @environment_id
      AND y.received_at >= @window_from AND y.received_at < @window_to AND y.received_at >= @received_floor
      AND y.app_protocol = @protocol::text
      AND (@has_service::boolean AND y.service_name = @service::text OR NOT @has_service::boolean AND y.service_name IS NULL)
      AND (@has_host::boolean AND (CASE WHEN y.app_protocol = 'mcp' THEN COALESCE(y.app_server, y.app_host) ELSE y.app_host END) = @host::text
        OR NOT @has_host::boolean AND (CASE WHEN y.app_protocol = 'mcp' THEN COALESCE(y.app_server, y.app_host) ELSE y.app_host END) IS NULL)
      AND (@has_template::boolean AND y.app_target_template = @template::text
        OR NOT @has_template::boolean AND y.app_target_template IS NULL)
      AND y.trace_id = s.trace_id AND y.span_id = s.span_id AND y.seq > s.seq)
  AND (s.pair_id IS NULL OR s.app_side IS DISTINCT FROM 'server')
  AND NOT EXISTS (SELECT 1 FROM span x WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id
    AND x.environment_id = @environment_id AND x.trace_id = s.trace_id AND x.received_at >= @received_floor
    AND ((x.step_name IS NOT NULL AND (x.step_kind IS NULL OR x.step_kind = 'generic'))
      OR (x.received_at >= @window_from AND x.received_at < @window_to
        AND (x.turn_kind = 'agent' OR x.llm_operation IS NOT NULL OR x.tool_name IS NOT NULL OR x.tool_kind IS NOT NULL))))
  AND NOT (s.app_protocol = 'http' AND EXISTS (SELECT 1 FROM span x WHERE x.tenant_id = @tenant_id
    AND x.project_id = @project_id AND x.environment_id = @environment_id AND x.trace_id = s.trace_id
    AND x.span_id = s.parent_span_id AND x.received_at >= @received_floor
    AND (x.llm_operation IS NOT NULL OR (x.tool_side = 'client' AND x.tool_server IS NOT NULL)
      OR (x.app_protocol = 'mcp' AND x.app_side = 'client'))))
ORDER BY s.received_at DESC, s.id DESC
LIMIT @row_limit::bigint;

-- name: AppCallSpansByID :many
-- The exact span rows of a calls page (row ids the page query chose), with the columns of DetailSpans.
SELECT s.id, s.seq, s.received_at, s.trace_id, s.span_id, s.parent_span_id, s.name, s.service_name, s.started_at, s.ended_at,
  s.status, s.conversation_key, s.conversation_title, s.end_user_ref, s.pipeline_ref, s.pipeline_name, s.step_name,
  s.step_kind, s.step_attempt, s.step_status, s.turn_kind, s.agent_name, s.agent_key, s.llm_operation, s.llm_model,
  s.llm_tokens_in, s.llm_tokens_out, s.llm_provider, s.llm_tokens_cache_read, s.llm_tokens_cache_write, s.tool_name, s.tool_kind, s.tool_side, s.tool_remote, s.tool_status, s.tool_server,
  s.tool_declared_op, s.pair_id, s.app_protocol, s.app_side, s.app_operation, s.app_scheme, s.app_host, s.app_port, s.app_target,
  s.app_target_template, s.app_template_derived, s.app_system, s.app_server, s.app_status_code, s.app_status, s.app_declared_op,
  s.app_access, s.app_access_basis, s.app_protocol_call, s.obs_kind, s.obs_data_source,
  s.selection_name, s.selection_reason, s.selection_received, s.prompt_name, s.prompt_version
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.id = ANY(@ids::bigint[]) AND s.received_at >= @floor;
