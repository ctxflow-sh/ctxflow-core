-- R4 H9: the state of the source NOW on every context item.
--
-- `context_item_lineage` gets five columns appended: the newest `source_event` of the same source
-- in the same environment, with no filter on t (the lineage verdict of C4 and C6 is still decided
-- at t and is not touched). A source with no event, an item with no source id, or an environment
-- with no source observer (S10) has all five NULL (`latest_observed_at IS NULL` = never observed). A deletion has version and hash NULL.
-- Read at query time, no cache. The lateral join is one index probe per item, backwards on
-- `source_event_source_only_idx` (tenant, project, environment, source_id, observed_at, id), which
-- already exists since 0030. `CREATE OR REPLACE VIEW` keeps the columns, the owner, the grants and
-- `security_invoker`; the guard re-checks the options and the read-only privileges.
CREATE OR REPLACE VIEW "context_item_lineage" WITH (security_invoker = on) AS
SELECT
  i.tenant_id, i.project_id, i.environment_id, i.turn_id, i.tool_call_id, i.context_item_id,
  i.rank, i.kind, i.item_ref, i.t, i.t_origin,
  v.validity, v.validity_reason_code, v.source_state, v.source_reason_code,
  v.published_hash, v.published_version, v.published_level, v.source_name,
  v.hash_origin, v.confidence, v.index_names, v.index_event_ids, v.source_event_ids,
  v.index_evidence_ids, v.source_evidence_ids,
  n.observed_at AS latest_observed_at, n.version AS latest_version,
  n.source_hash AS latest_hash, n.deleted AS latest_deleted, n.level AS latest_level
FROM (
  SELECT ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, tc.id AS tool_call_id,
         ci.id AS context_item_id, ci.rank, ci.kind, ci.item_ref,
         coalesce(tc.started_at, tu.started_at) AS t,
         CASE WHEN tc.started_at IS NOT NULL THEN 'tool_call'
              WHEN tu.started_at IS NOT NULL THEN 'turn' END AS t_origin,
         nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
         ci.source_key,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
         s.has_s9, s.has_s10
  FROM context_item ci
  JOIN tool_call tc ON tc.id = ci.tool_call_id
  JOIN turn tu ON tu.id = tc.turn_id
  CROSS JOIN LATERAL (
    SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
           coalesce(bool_or(es.signal = 'S10'), false) AS has_s10
    FROM environment_signal es
    WHERE es.tenant_id = ci.tenant_id AND es.project_id = ci.project_id
      AND es.environment_id = ci.environment_id AND es.signal IN ('S9', 'S10')
  ) s
) i
CROSS JOIN LATERAL lineage_verdict(i.tenant_id, i.project_id, i.environment_id, i.kind,
  i.item_ref, i.source_id, i.source_key, i.span_hash, i.span_version, i.t, i.has_s9,
  i.has_s10) v
LEFT JOIN LATERAL (
  SELECT e.observed_at, e.op = 'delete' AS deleted, e.level,
         CASE WHEN e.op = 'delete' THEN NULL ELSE e.version END AS version,
         CASE WHEN e.op = 'delete' OR e.level = 'N1' THEN NULL ELSE e.source_hash END AS source_hash
  FROM source_event e
  WHERE i.source_key IS NOT NULL AND i.has_s10
    AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
    AND e.environment_id = i.environment_id AND e.source_id = i.source_key
  ORDER BY e.observed_at DESC, e.id DESC LIMIT 1
) n ON true;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relname = 'context_item_lineage' AND c.relkind = 'v'
      AND 'security_invoker=on' = ANY (c.reloptions)) THEN
    RAISE EXCEPTION 'context_item_lineage: view without security_invoker';
  END IF;
  IF NOT has_table_privilege('ctxflow_app', 'context_item_lineage', 'SELECT')
     OR has_table_privilege('ctxflow_app', 'context_item_lineage', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'context_item_lineage', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'context_item_lineage', 'DELETE') THEN
    RAISE EXCEPTION 'context_item_lineage: the view must be SELECT-only for ctxflow_app';
  END IF;
END $$;
