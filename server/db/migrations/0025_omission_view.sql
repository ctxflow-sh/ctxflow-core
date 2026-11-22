-- Omissions (M07 T7): what a turn shows it lacks, as one view over the derived tables (computed on
-- read, no aggregate table). One row per (turn, kind, subject); `reason_code` is the machine code
-- and `reason` the text for people. Wording: "no overlap detected", never "ignored" (the precision
-- of the overlap score against human judgment is unknown). Evidence: the ids of the derived rows
-- that prove it (`tool_call_ids`, `context_item_ids`, `usage_assessment_ids`) and the sorted,
-- distinct `evidence_event.seq` of those rows and of the turn (`evidence_ids`).
-- `security_invoker = on`: the RLS of the derived tables applies to the caller (tenant AND project
-- set, see withTenant). Read only for the app role. Same shape as the metric views of 0024: each
-- branch is `FROM turn t` plus lookups by turn, so a filter on the chain key, `occurred_at`
-- (index `turn_occurred_idx`) or `agent_id` is a filter on `turn` and the cost follows the slice.
-- A kind whose signals are missing in the environment is hidden by the reader (see README).
--
-- Kinds (also in README, "Omissions"; follows the spike, reconcile/omissions.py):
--   context_ignored  a scored item (`lexical-overlap-v1`, linked to a retrieved context item) with
--                    no overlap detected (`used` false), only in turns whose assessments are all
--                    `complete` (the same rule as M8: an incomplete turn is no basis for the claim).
--   no_retrieval     an agent turn of an agent that makes retrieval calls, with none in the turn and no remote client call without a
--                    server twin (such a call could have been the retrieval: "surely none").
--   tool_failed      a tool call (any kind, either side) with status `error`; the client and the
--                    server call of one pair count once.
CREATE VIEW "omission" WITH (security_invoker = on) AS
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
         AS evidence_ids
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
       'no_retrieval', '', 'no_retrieval_call',
       'The turn has no retrieval call',
       x.call_ids, '{}'::bigint[], '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids) e ORDER BY e)
FROM turn t
CROSS JOIN LATERAL (
  SELECT coalesce(array_agg(c.id ORDER BY c.id), '{}')::bigint[] AS call_ids,
         ARRAY(SELECT DISTINCT e FROM tool_call c2, unnest(c2.evidence_ids) e
               WHERE c2.turn_id = t.id ORDER BY e) AS evidence_ids,
         coalesce(bool_or(c.kind = 'retrieval'), false) AS has_retrieval,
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
             WHERE c2.id = ANY (x.call_ids) ORDER BY e)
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
) x;
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "omission" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "omission" TO ctxflow_app;
--> statement-breakpoint
-- Guard: the view runs with the privileges of its caller (RLS applies) and is read only.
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
