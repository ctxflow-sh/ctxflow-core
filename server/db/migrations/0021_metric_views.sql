-- Usage analytics views (M07 T6, core-architecture P8: numerator and denominator, never only a
-- percentage). One row per turn and metric, from the derived tables only (never the ledger), so a
-- reader sums `numerator` and `denominator` over any slice: environment, time range (`occurred_at`),
-- agent (`agent_id`). Rows with a zero denominator are not emitted: a turn that has nothing to
-- count adds nothing. `occurred_at` is the start of the turn, else its end, else its row creation
-- time, so every turn falls in some time slice and slices add up (same expression as the index
-- `turn_occurred_idx` of 0020). `security_invoker = on`: the policies of the derived tables apply
-- to the caller (tenant AND project must both be set, see withTenant). Read only for the app role.
-- Every view is built as `FROM turn t CROSS JOIN LATERAL (aggregate of the turn)`, with indexed
-- lookups by turn: a filter on the chain key, `occurred_at` (index `turn_occurred_idx` of 0020)
-- or `agent_id` is a filter on `turn`, so the cost follows the slice and never the project.
--
-- A call that is one side of a pair: the same `pair_id` in the same turn on the other side. A
-- client call has a twin only when a server span carries its `pair_id` (`pair_id` alone is not
-- proof: the OTel GenAI adapter sets it from `gen_ai.tool.call.id` even without a server span).
--
-- Definitions (also in README, "Metrics"):
--   M3  retrieval calls that returned at least one identified item / retrieval calls. A pair of
--       retrieval calls counts once (the server call) and its items may be on either side.
--   M4  server tool calls (kind tool) whose turn names a conversation and a user / server tool calls.
--   M5  turns whose remote client tool calls all have a server twin and with no unresolved item /
--       agent turns (a turn synthesized from server-only spans, with no client call, is out).
--   M8  (usage, `lexical-overlap-v1` assessments, turns whose assessments are all `complete` only)
--       used items / scored items, counting only assessments linked to a retrieved context item.
--   M8_SCORED  linked scored items / context items of the turn, in complete turns.
--   M8_COMPLETE  turns whose assessments are all complete / turns with an assessment.
--   M8_UNLINKED  scored assessments with no context item (numerator) / scored assessments, in any
--       turn: reported apart, never part of M8.
CREATE VIEW "metric_m3" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M3'::text AS metric,
       t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       x.numerator, x.denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT (count(*) FILTER (WHERE calls.has_items))::bigint AS numerator,
         count(*)::bigint AS denominator
  FROM (
    SELECT EXISTS (SELECT 1 FROM context_item i WHERE i.tool_call_id = c.id)
        OR EXISTS (SELECT 1 FROM tool_call w JOIN context_item i ON i.tool_call_id = w.id
                   WHERE w.turn_id = c.turn_id AND w.pair_id = c.pair_id
                     AND w.side <> c.side) AS has_items
    FROM tool_call c
    WHERE c.turn_id = t.id AND c.kind = 'retrieval'
      AND NOT (c.side = 'client' AND EXISTS (
            SELECT 1 FROM tool_call s
            WHERE s.turn_id = c.turn_id AND s.pair_id = c.pair_id
              AND s.side = 'server' AND s.kind = 'retrieval'))
  ) calls
) x
WHERE x.denominator > 0;
--> statement-breakpoint
CREATE VIEW "metric_m4" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M4'::text AS metric,
       t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       (CASE WHEN t.conversation_id IS NOT NULL AND t.principal_id IS NOT NULL
             THEN x.n ELSE 0 END)::bigint AS numerator,
       x.n::bigint AS denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT count(*) AS n FROM tool_call c
  WHERE c.turn_id = t.id AND c.side = 'server' AND coalesce(c.kind, 'tool') = 'tool'
) x
WHERE x.n > 0;
--> statement-breakpoint
CREATE VIEW "metric_m5" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M5'::text AS metric,
       t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       (CASE WHEN x.unmatched = 0 AND y.unresolved = 0 THEN 1 ELSE 0 END)::bigint AS numerator,
       1::bigint AS denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT (count(*) FILTER (WHERE c.side = 'client'))::bigint AS n_client,
         (count(*) FILTER (WHERE c.side = 'client' AND c.remote AND NOT EXISTS (
            SELECT 1 FROM tool_call s
            WHERE s.turn_id = c.turn_id AND s.pair_id = c.pair_id AND s.side = 'server')))::bigint
           AS unmatched
  FROM tool_call c WHERE c.turn_id = t.id
) x
CROSS JOIN LATERAL (
  SELECT count(*)::bigint AS unresolved
  FROM tool_call c JOIN context_item i ON i.tool_call_id = c.id
  WHERE c.turn_id = t.id AND i.confidence = 'unresolved'
) y
WHERE t.method <> 'trace-root' OR x.n_client > 0;
--> statement-breakpoint
CREATE VIEW "metric_m8" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, m.metric, t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       m.numerator, m.denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT count(*) AS n_rows,
         coalesce(bool_and(coalesce(a.complete, false)), false) AS is_complete,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NOT NULL))::bigint
           AS linked_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NOT NULL
                             AND a.used))::bigint AS used_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NULL))::bigint
           AS unlinked_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL))::bigint AS scored_n
  FROM usage_assessment a
  WHERE a.turn_id = t.id AND a.scoring_method = 'lexical-overlap-v1'
) u
CROSS JOIN LATERAL (
  SELECT count(DISTINCT i.item_ref)::bigint AS n
  FROM tool_call c JOIN context_item i ON i.tool_call_id = c.id
  WHERE c.turn_id = t.id AND u.n_rows > 0
) r
CROSS JOIN LATERAL (
  VALUES ('M8'::text, u.used_n, u.linked_n, u.is_complete AND u.linked_n > 0),
         ('M8_SCORED', u.linked_n, r.n, u.is_complete AND r.n > 0),
         ('M8_COMPLETE', CASE WHEN u.is_complete THEN 1::bigint ELSE 0::bigint END, 1::bigint, true),
         ('M8_UNLINKED', u.unlinked_n, u.scored_n, u.unlinked_n > 0)
) m(metric, numerator, denominator, emit)
WHERE u.n_rows > 0 AND m.emit;
--> statement-breakpoint
-- All metrics in one relation: what the read API queries.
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
