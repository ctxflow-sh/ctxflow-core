-- Omission `no_retrieval` on turns with tool calls: low confidence, not silence. A turn with a tool
-- call of kind `tool` and no retrieval call may be an action ("mark X done": no document context
-- needed) or a lookup the agent answered from memory (get_employee, then a policy answer). The data
-- cannot tell which, so the view still emits the omission, with `confidence = 'low'`, reason code
-- `no_retrieval_tools_only` and the reason "The turn used tools but no retrieval". A turn with no tool
-- call at all and no retrieval stays `high`. Readers count only `high` rows (counters, metrics,
-- Health); the turn detail and the omission list show both, marked. New last column `confidence`
-- ('high' | 'low') on every branch; the other branches are always `high`; the rest is 0031.
-- Depends on the existence of a `tool` call only, not on how client and server calls are paired.
-- A view: no data to recompute.
CREATE OR REPLACE VIEW "omission" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, t.id AS turn_id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       'context_ignored'::text AS kind,
       x.item_ref AS subject,
       'no_overlap'::text AS reason_code,
       format('No overlap detected between the item and the answer (score %s, threshold %s)',
              x.score, coalesce(x.threshold::text, 'unknown')) AS reason,
       ARRAY[x.tool_call_id]::bigint[] AS tool_call_ids,
       ARRAY[x.context_item_id]::bigint[] AS context_item_ids,
       ARRAY[x.id]::bigint[] AS usage_assessment_ids,
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids || x.item_evidence_ids) e ORDER BY e)
         AS evidence_ids,
       'high'::text AS confidence
FROM turn t
CROSS JOIN LATERAL (
  SELECT a.id, a.item_ref, a.score, a.threshold, a.evidence_ids,
         i.id AS context_item_id, i.tool_call_id, i.evidence_ids AS item_evidence_ids
  FROM usage_assessment a
  JOIN context_item i ON i.id = a.context_item_id
  WHERE a.turn_id = t.id AND a.scoring_method = 'lexical-overlap-v1'
    AND a.score IS NOT NULL AND NOT a.used
    AND NOT EXISTS (SELECT 1 FROM usage_assessment b
                    WHERE b.turn_id = t.id AND b.scoring_method = 'lexical-overlap-v1'
                      AND b.complete IS NOT TRUE)
  OFFSET 0 -- planner fence: keeps the per-turn lookup; do not remove
) x
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'no_retrieval', '',
       CASE WHEN x.has_action THEN 'no_retrieval_tools_only' ELSE 'no_retrieval_call' END,
       CASE WHEN x.has_action THEN 'The turn used tools but no retrieval'
            ELSE 'The turn has no retrieval call' END,
       x.call_ids, '{}'::bigint[], '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids) e ORDER BY e),
       CASE WHEN x.has_action THEN 'low' ELSE 'high' END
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
       x.call_ids, '{}'::bigint[], '{}'::bigint[],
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
       ARRAY[x.tool_call_id]::bigint[], ARRAY[x.context_item_id]::bigint[], '{}'::bigint[],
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
WHERE v.source_state = 'stale';
--> statement-breakpoint
-- Guard: the view keeps security_invoker and stays read only for the app role.
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relname = 'omission' AND c.relkind = 'v'
      AND 'security_invoker=on' = ANY (c.reloptions)) THEN
    RAISE EXCEPTION 'omission: view without security_invoker';
  END IF;
  IF NOT has_table_privilege('ctxflow_app', 'omission', 'SELECT')
     OR has_table_privilege('ctxflow_app', 'omission', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'omission', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'omission', 'DELETE') THEN
    RAISE EXCEPTION 'omission: the view must be SELECT-only for ctxflow_app';
  END IF;
END $$;
