-- Consulted catalog, second review fix (M07 T8). The view of 0021 kept one row per (turn, item,
-- source), so the other `source_version` values seen in the same turn were lost. Now it has every
-- context item, and `first_in_turn` marks the one that counts for the counters (retrieved, turns,
-- used, assessed); versions are read from all rows. Only the view changes.
DROP VIEW "consulted_item";
--> statement-breakpoint
CREATE VIEW "consulted_item" WITH (security_invoker = on) AS
SELECT
  x.tenant_id,
  x.project_id,
  x.environment_id,
  x.turn_id,
  x.context_item_id,
  x.kind,
  x.item_ref,
  x.source_id,
  x.source_md5,
  x.source_version,
  x.retrieved_at,
  (x.rn = 1) AS first_in_turn,
  u.assessed,
  u.used
FROM (
  SELECT
    ci.tenant_id,
    ci.project_id,
    ci.environment_id,
    tc.turn_id,
    ci.id AS context_item_id,
    ci.kind,
    ci.item_ref,
    nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
    ci.source_md5,
    nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS source_version,
    -- Turn start; the creation time of the item when the turn has no start time.
    coalesce(t.started_at, ci.created_at) AS retrieved_at,
    -- Quals on the PARTITION BY columns (tenant, project, environment, source_md5) are pushed down.
    row_number() OVER (
      PARTITION BY ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, ci.item_ref,
        nullif(ci.declared_c1 ->> 'ctxflow.source_id', ''), ci.source_md5
      ORDER BY ci.id
    ) AS rn
  FROM "context_item" ci
  JOIN "tool_call" tc ON tc.id = ci.tool_call_id
  JOIN "turn" t ON t.id = tc.turn_id
) x
CROSS JOIN LATERAL (
  SELECT
    (count(*) > 0)::int AS assessed,
    coalesce(bool_or(ua.used)::int, 0) AS used
  FROM "usage_assessment" ua
  WHERE ua.turn_id = x.turn_id
    AND ua.item_ref = x.item_ref
    AND ua.scoring_method = 'lexical-overlap-v1'
) u;
