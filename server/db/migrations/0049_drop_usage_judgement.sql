-- Drop the context-usage judgement: ctxflow only states which chunks were delivered to the LLM
-- (retrieved in the turn, `context_item`). Nothing computes or stores a usage verdict any more.
--
-- Removes the tables `usage_assessment` and `usage_unevaluated`, the index
-- `evidence_event_usage_link_idx` (it served the `ctxflow.usage` span lookup) and the view
-- `metric_m8`; the `S7` rows of `environment_signal` go too (the `signal_kind` enum keeps `S7`).
-- Recreates `consulted_item` without `assessed` / `used`, `metric_turn` without M8 and `omission`
-- without the `context_ignored` branch and the `usage_assessment_ids` column. Every dropped object
-- is named: no CASCADE, so a dependent nobody listed fails the migration instead of vanishing.
-- Order: dependents first (`metric_turn` reads `metric_m8`; `consulted_item`, `metric_m8` and
-- `omission` read `usage_assessment`). Forward only: the dropped rows were recomputable from the
-- ledger, and no later release reads them.
DROP VIEW "metric_turn";
--> statement-breakpoint
DROP VIEW "metric_m8";
--> statement-breakpoint
CREATE VIEW "metric_turn" WITH (security_invoker = on) AS
SELECT * FROM metric_m3
UNION ALL SELECT * FROM metric_m4
UNION ALL SELECT * FROM metric_m5;
--> statement-breakpoint
-- `omission` without the `context_ignored` branch and without `usage_assessment_ids` (a view whose
-- columns change is dropped and created again). The other branches are those of 0048.
DROP VIEW "omission";
--> statement-breakpoint
CREATE VIEW "omission" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, t.id AS turn_id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       'no_retrieval'::text AS kind,
       ''::text AS subject,
       CASE WHEN x.has_action THEN 'no_retrieval_tools_only' ELSE 'no_retrieval_call' END AS reason_code,
       CASE WHEN x.has_action THEN 'The turn used tools but no retrieval'
            ELSE 'The turn has no retrieval call' END AS reason,
       x.call_ids AS tool_call_ids, '{}'::bigint[] AS context_item_ids,
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids) e ORDER BY e) AS evidence_ids,
       CASE WHEN x.has_action THEN 'low' ELSE 'high' END AS confidence
FROM turn t
CROSS JOIN LATERAL (
  SELECT coalesce(array_agg(c.id ORDER BY c.id), '{}')::bigint[] AS call_ids,
         ARRAY(SELECT DISTINCT e FROM tool_call c2, unnest(c2.evidence_ids) e
               WHERE c2.turn_id = t.id ORDER BY e) AS evidence_ids,
         coalesce(bool_or(c.kind = 'retrieval'), false) AS has_retrieval,
         coalesce(bool_or(c.kind = 'tool'), false) AS has_action,
         coalesce(bool_or(c.side = 'client'), false) AS has_client,
         coalesce(bool_or(c.side = 'client' AND c.remote AND NOT EXISTS (
            SELECT 1 FROM tool_call s
            WHERE s.turn_id = c.turn_id AND s.pair_id = c.pair_id AND s.side = 'server')), false)
           AS has_unlinked
  FROM tool_call c WHERE c.turn_id = t.id
) x
WHERE (t.method <> 'trace-root' OR x.has_client)
  -- Per agent: a turn of an agent that never makes retrieval calls is not an omission. The set of
  -- agents is one uncorrelated InitPlan (agent ids are unique, RLS limits it to the project). The
  -- CASE keeps it lazy: it runs once, and only when a turn gets this far. No agent: the reader's
  -- environment-level check applies.
  AND CASE WHEN x.has_retrieval OR x.has_unlinked THEN false
           WHEN t.agent_id IS NULL THEN true
           ELSE t.agent_id = ANY (ARRAY(
                  SELECT DISTINCT t2.agent_id FROM turn t2 JOIN tool_call r ON r.turn_id = t2.id
                  WHERE r.kind = 'retrieval' AND t2.agent_id IS NOT NULL)) END
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'tool_failed', x.subject, 'tool_error',
       format('Tool call %s ended with status error (%s side)', x.tool_name, x.sides),
       x.call_ids, '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids) e
             UNION SELECT e FROM tool_call c2, unnest(c2.evidence_ids) e
             WHERE c2.id = ANY (x.call_ids) ORDER BY e),
       'high'
FROM turn t
CROSS JOIN LATERAL (
  SELECT CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END AS subject,
         (array_agg(c.tool_name ORDER BY (c.side = 'server') DESC, c.id))[1] AS tool_name,
         string_agg(DISTINCT c.side, ' and ' ORDER BY c.side) FILTER (WHERE c.status = 'error') AS sides,
         array_agg(c.id ORDER BY c.id)::bigint[] AS call_ids
  FROM tool_call c
  WHERE c.turn_id = t.id
  GROUP BY CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END
  HAVING bool_or(c.status = 'error')
) x
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'stale_context', x.item_ref, v.source_reason_code,
       format('The source of the item was no longer the published one when it was retrieved (%s)',
              v.source_reason_code),
       ARRAY[x.tool_call_id]::bigint[], ARRAY[x.context_item_id]::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.call_evidence_ids
                                           || x.item_evidence_ids || v.index_evidence_ids
                                           || v.source_evidence_ids) e ORDER BY e),
       'high'
FROM turn t
CROSS JOIN LATERAL c6_turn_items(t.id) x
CROSS JOIN LATERAL (
  SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
         coalesce(bool_or(es.signal = 'S10'), false) AS has_s10
  FROM environment_signal es
  WHERE es.tenant_id = t.tenant_id AND es.project_id = t.project_id
    AND es.environment_id = t.environment_id AND es.signal IN ('S9', 'S10')
) s
CROSS JOIN LATERAL lineage_verdict(t.tenant_id, t.project_id, t.environment_id, x.kind,
  x.item_ref, x.source_id, x.source_key, x.span_hash, x.span_version, x.t,
  s.has_s9, s.has_s10) v
WHERE v.source_state = 'stale';;
--> statement-breakpoint
-- `consulted_item` without `assessed` / `used`: the rest is the view of 0040. `retrieved_chunk_ref`
-- (0040) reads it by name inside its body, so it needs no change.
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
  (x.rn = 1) AS first_in_turn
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
  -- An item with no id of its own (ADR-013) is no chunk of the catalog.
  WHERE ci.identified
) x;
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "metric_turn", "omission", "consulted_item" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "metric_turn", "omission", "consulted_item" TO ctxflow_app;
--> statement-breakpoint
DROP TABLE "usage_assessment";
--> statement-breakpoint
DROP TABLE "usage_unevaluated";
--> statement-breakpoint
DROP INDEX "evidence_event_usage_link_idx";
--> statement-breakpoint
-- The S7 rows. The migration role has no `app.tenant_id` and the policies are FORCEd, so a plain
-- DELETE matches no row (as in 0013): FORCE is lifted on the two tables for the statements and set
-- again right after, in the migration transaction (ALTER TABLE takes ACCESS EXCLUSIVE). The links
-- that point at the S7 rows go first.
ALTER TABLE "environment_signal" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_link" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
DELETE FROM "evidence_link" WHERE "entity_kind" = 'environment_signal'
  AND "entity_id" IN (SELECT "id" FROM "environment_signal" WHERE "signal" = 'S7');
--> statement-breakpoint
DELETE FROM "environment_signal" WHERE "signal" = 'S7';
--> statement-breakpoint
-- Guard, while FORCE is off (with it on, the owner sees no row and the check would pass for nothing).
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "environment_signal" WHERE "signal" = 'S7') THEN
    RAISE EXCEPTION 'usage judgement: S7 rows were not deleted';
  END IF;
END $$;
--> statement-breakpoint
ALTER TABLE "evidence_link" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "environment_signal" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
-- Guard: the views keep `security_invoker` and are read only for the app role; nothing of the
-- judgement is left, and nothing the app reads still names it.
DO $$
DECLARE
  f text;
BEGIN
  FOREACH f IN ARRAY ARRAY['metric_turn', 'omission', 'consulted_item'] LOOP
    IF NOT EXISTS (
      SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      WHERE n.nspname = 'public' AND c.relname = f AND c.relkind = 'v'
        AND 'security_invoker=on' = ANY (c.reloptions)) THEN
      RAISE EXCEPTION '%: view without security_invoker', f;
    END IF;
    IF NOT has_table_privilege('ctxflow_app', f, 'SELECT')
       OR has_table_privilege('ctxflow_app', f, 'INSERT')
       OR has_table_privilege('ctxflow_app', f, 'UPDATE')
       OR has_table_privilege('ctxflow_app', f, 'DELETE') THEN
      RAISE EXCEPTION '%: the view must be SELECT-only for ctxflow_app', f;
    END IF;
  END LOOP;
  IF EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public'
      AND c.relname IN ('usage_assessment', 'usage_unevaluated', 'metric_m8', 'evidence_event_usage_link_idx')) THEN
    RAISE EXCEPTION 'usage judgement: an object was not dropped';
  END IF;
  FOREACH f IN ARRAY ARRAY['environment_signal', 'evidence_link'] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                   WHERE n.nspname = 'public' AND c.relname = f AND c.relrowsecurity AND c.relforcerowsecurity) THEN
      RAISE EXCEPTION '%: row level security is not enforced', f;
    END IF;
  END LOOP;
END $$;
