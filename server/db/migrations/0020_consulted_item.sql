-- Consulted catalog (M07 T8): one row per context item with its retrieval time, its C1 source and
-- how many usage assessments it has (and how many say "used"). The catalog endpoints group this
-- view by source or by item_ref; the grouping depends on the caller's filters, so it is not stored.
-- security_invoker = on: the view runs with the privileges (and RLS) of the caller, so the
-- tenant/project policies of context_item, tool_call, turn and usage_assessment apply.
CREATE VIEW "consulted_item" WITH (security_invoker = on) AS
SELECT
  ci.tenant_id,
  ci.project_id,
  ci.environment_id,
  ci.id AS context_item_id,
  tc.turn_id,
  ci.kind,
  ci.item_ref,
  nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
  nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS source_version,
  coalesce(t.started_at, ci.created_at) AS retrieved_at,
  coalesce(u.assessed, 0) AS assessed,
  coalesce(u.used, 0) AS used
FROM "context_item" ci
JOIN "tool_call" tc ON tc.id = ci.tool_call_id
JOIN "turn" t ON t.id = tc.turn_id
LEFT JOIN LATERAL (
  SELECT count(*)::int AS assessed, (count(*) FILTER (WHERE ua.used))::int AS used
  FROM "usage_assessment" ua
  WHERE ua.context_item_id = ci.id
) u ON true;
