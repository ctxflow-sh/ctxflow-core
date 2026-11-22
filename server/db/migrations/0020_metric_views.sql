-- Usage analytics views (M07 T6, core-architecture P8: numerator and denominator, never only a
-- percentage). One row per turn and metric, from the derived tables only (never the ledger), so a
-- reader sums `numerator` and `denominator` over any slice: environment, time range (`occurred_at`),
-- agent (`agent_id`). Rows with a zero denominator are not emitted: a turn that has nothing to
-- count adds nothing. `security_invoker = on`: the policies of the derived tables apply to the
-- caller (tenant AND project must both be set, see withTenant). Read only for the app role.
--
-- NOTE: numbered 0020 on branch feat/usage-analytics; another branch adds a migration in parallel,
-- renumber at merge.
--
-- Definitions (also in README, "Metrics"):
--   M3  retrieval calls that returned at least one identified item / retrieval calls.
--   M4  server tool calls whose turn names a conversation and a user / server tool calls.
--   M5  turns whose client tool calls all have a server counterpart and with no unresolved item /
--       turns (agent turns only: turns the normalizer synthesized from non-agent spans are out).
--   M8  (usage, from usage_assessment, turns whose every assessment is `complete` only)
--       used items / scored items.
--   M8_SCORED  scored items that are context items of the turn / context items of the turn.
--   M8_COMPLETE  turns whose assessments are all complete / turns with a usage assessment.
CREATE VIEW "metric_m3" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M3'::text AS metric,
       t.id AS turn_id, t.agent_id, coalesce(t.started_at, t.ended_at) AS occurred_at,
       (count(*) FILTER (WHERE EXISTS (
          SELECT 1 FROM context_item i WHERE i.tool_call_id = c.id)))::bigint AS numerator,
       count(*)::bigint AS denominator
FROM turn t
JOIN tool_call c ON c.turn_id = t.id
WHERE c.kind = 'retrieval' AND (c.side = 'server' OR c.pair_id IS NULL)
GROUP BY t.id;
--> statement-breakpoint
CREATE VIEW "metric_m4" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M4'::text AS metric,
       t.id AS turn_id, t.agent_id, coalesce(t.started_at, t.ended_at) AS occurred_at,
       (CASE WHEN t.conversation_id IS NOT NULL AND t.principal_id IS NOT NULL
             THEN count(*) ELSE 0 END)::bigint AS numerator,
       count(*)::bigint AS denominator
FROM turn t
JOIN tool_call c ON c.turn_id = t.id
WHERE c.side = 'server' AND coalesce(c.kind, 'tool') = 'tool'
GROUP BY t.id;
--> statement-breakpoint
CREATE VIEW "metric_m5" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M5'::text AS metric,
       t.id AS turn_id, t.agent_id, coalesce(t.started_at, t.ended_at) AS occurred_at,
       (CASE WHEN NOT EXISTS (
               SELECT 1 FROM tool_call c
               WHERE c.turn_id = t.id AND c.side = 'client' AND c.pair_id IS NULL)
              AND NOT EXISTS (
               SELECT 1 FROM tool_call c JOIN context_item i ON i.tool_call_id = c.id
               WHERE c.turn_id = t.id AND i.confidence = 'unresolved')
             THEN 1 ELSE 0 END)::bigint AS numerator,
       1::bigint AS denominator
FROM turn t
WHERE t.method <> 'trace-root';
--> statement-breakpoint
-- One assessment per (turn, item) even when several scoring methods scored it: the first method
-- by name, so the figure never counts an item twice. `turn_id` is null while the turn is unknown.
CREATE VIEW "metric_m8" WITH (security_invoker = on) AS
WITH one AS (
  SELECT DISTINCT ON (a.tenant_id, a.project_id, a.environment_id, a.turn_trace_id, a.item_ref)
         a.turn_id, a.context_item_id, a.score, a.used, a.complete
  FROM usage_assessment a
  WHERE a.turn_id IS NOT NULL
  ORDER BY a.tenant_id, a.project_id, a.environment_id, a.turn_trace_id, a.item_ref,
           a.scoring_method
),
per_turn AS (
  SELECT turn_id,
         coalesce(bool_and(coalesce(complete, false)), false) AS is_complete,
         (count(*) FILTER (WHERE score IS NOT NULL AND used))::bigint AS used_n,
         (count(*) FILTER (WHERE score IS NOT NULL))::bigint AS scored_n,
         (count(*) FILTER (WHERE score IS NOT NULL AND context_item_id IS NOT NULL))::bigint
           AS scored_linked_n
  FROM one GROUP BY turn_id
),
items AS (
  SELECT c.turn_id, count(DISTINCT i.item_ref)::bigint AS n
  FROM tool_call c JOIN context_item i ON i.tool_call_id = c.id
  GROUP BY c.turn_id
),
facts AS (
  SELECT t.tenant_id, t.project_id, t.environment_id, t.id AS turn_id, t.agent_id,
         coalesce(t.started_at, t.ended_at) AS occurred_at,
         p.is_complete, p.used_n, p.scored_n, p.scored_linked_n, coalesce(it.n, 0) AS retrieved_n
  FROM per_turn p
  JOIN turn t ON t.id = p.turn_id
  LEFT JOIN items it ON it.turn_id = p.turn_id
)
SELECT tenant_id, project_id, environment_id, 'M8'::text AS metric, turn_id, agent_id, occurred_at,
       used_n AS numerator, scored_n AS denominator
FROM facts WHERE is_complete AND scored_n > 0
UNION ALL
SELECT tenant_id, project_id, environment_id, 'M8_SCORED', turn_id, agent_id, occurred_at,
       least(scored_linked_n, retrieved_n), retrieved_n
FROM facts WHERE is_complete AND retrieved_n > 0
UNION ALL
SELECT tenant_id, project_id, environment_id, 'M8_COMPLETE', turn_id, agent_id, occurred_at,
       CASE WHEN is_complete THEN 1 ELSE 0 END::bigint, 1::bigint
FROM facts;
--> statement-breakpoint
-- All metrics in one relation: what the read API queries (one scan per request).
CREATE VIEW "metric_turn" WITH (security_invoker = on) AS
SELECT * FROM metric_m3
UNION ALL SELECT * FROM metric_m4
UNION ALL SELECT * FROM metric_m5
UNION ALL SELECT * FROM metric_m8;
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "metric_m3", "metric_m4", "metric_m5", "metric_m8", "metric_turn" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "metric_m3", "metric_m4", "metric_m5", "metric_m8", "metric_turn" TO ctxflow_app;
--> statement-breakpoint
-- Guard: every view runs with the privileges of its caller (RLS applies) and is read only.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'v'
    AND c.relname IN ('metric_m3', 'metric_m4', 'metric_m5', 'metric_m8', 'metric_turn')
    AND NOT coalesce('security_invoker=on' = ANY (c.reloptions), false);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'view without security_invoker: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'v'
    AND c.relname IN ('metric_m3', 'metric_m4', 'metric_m5', 'metric_m8', 'metric_turn')
    AND (NOT has_table_privilege('ctxflow_app', c.oid, 'SELECT')
         OR has_table_privilege('ctxflow_app', c.oid, 'INSERT')
         OR has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
         OR has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'metric views must be SELECT-only for ctxflow_app: %', bad;
  END IF;
END $$;
