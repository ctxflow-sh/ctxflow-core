-- name: SelectionSteps :many
-- What the selection steps (rerank and select) of a window received and left out, one row per step name and reason, from
-- what each call declared: nothing is inferred. The calls are narrowed first (index span_selection_received_idx), a span
-- sent again counts once, and span_document is read for those calls only. A step is named as the turn view names it.
-- A failed call counts in failed_calls only. A call that did not say what it received, or has fewer item rows than it
-- said it received (it did not say what it kept), counts in calls and is left out of received, discarded and the rate.
-- An item with neither an id nor a text hash counts in neither received nor discarded, as in every other figure.
-- A span sent again after as_of does not hide the version the pages are read at.
WITH steps AS MATERIALIZED (
  SELECT s.id, coalesce(nullif(s.selection_name, ''), nullif(s.tool_name, ''), s.name) AS step, s.selection_reason AS reason,
    s.selection_received AS received, coalesce(s.tool_status, s.status) IS NOT DISTINCT FROM 'error' AS failed
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.received_at >= @range_from::timestamptz AND s.received_at < @range_to::timestamptz AND s.received_at <= @as_of::timestamptz
    AND s.tool_kind IN ('rerank', 'select')
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
      AND l.received_at >= @received_floor AND l.received_at <= @as_of::timestamptz AND l.trace_id = s.trace_id AND l.span_id = s.span_id AND l.seq > s.seq)),
items AS (
  SELECT d.span_id, count(DISTINCT (d.kind, d.item_ref)) AS listed, count(DISTINCT (d.kind, d.item_ref)) FILTER (WHERE d.item_ref LIKE 'unverifiable:%') AS unnamed,
    count(*) FILTER (WHERE d.dropped AND d.item_ref NOT LIKE 'unverifiable:%') AS discarded
  FROM steps st JOIN span_document d ON d.span_id = st.id
  WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND NOT st.failed AND st.received IS NOT NULL
  GROUP BY d.span_id),
calls AS (
  SELECT st.step, st.reason, st.failed, st.received IS NULL AS no_input,
    coalesce(coalesce(i.listed, 0) >= st.received, false) AS counted,
    greatest(st.received - coalesce(i.unnamed, 0), 0) AS received, coalesce(i.discarded, 0) AS discarded
  FROM steps st LEFT JOIN items i ON i.span_id = st.id),
grouped AS (
  SELECT c.step, c.reason,
    count(*) FILTER (WHERE NOT c.failed) AS calls,
    count(*) FILTER (WHERE c.failed) AS failed_calls,
    count(*) FILTER (WHERE NOT c.failed AND c.no_input) AS calls_without_input,
    count(*) FILTER (WHERE NOT c.failed AND NOT c.no_input AND NOT c.counted) AS calls_without_output,
    coalesce(sum(c.received) FILTER (WHERE NOT c.failed AND c.counted), 0) AS received,
    coalesce(sum(c.discarded) FILTER (WHERE NOT c.failed AND c.counted), 0) AS discarded
  FROM calls c
  GROUP BY c.step, c.reason)
SELECT g.step::text AS step, g.reason, g.calls::bigint AS calls, g.failed_calls::bigint AS failed_calls,
  g.calls_without_input::bigint AS calls_without_input, g.calls_without_output::bigint AS calls_without_output,
  g.received::bigint AS received, g.discarded::bigint AS discarded
FROM grouped g
ORDER BY g.discarded::float8 / nullif(g.received, 0) DESC NULLS LAST, g.received DESC, g.step, g.reason NULLS LAST
LIMIT @row_limit::bigint OFFSET @row_offset::bigint;
