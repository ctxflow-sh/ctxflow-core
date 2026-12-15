-- C6 and `stale_context` do not judge synthesized turns.
--
-- A turn the normalizer synthesizes on the root of a trace without an `agent.turn` span
-- (`method = 'trace-root'`) is outside the turns that count as agent turns and outside M8. The metric views
-- (`metric_m5`) and the `omission` view already keep it only when it has a client tool call
-- (`t.method <> 'trace-root' OR has a client call`); `c6_turn_items` now applies the same rule.
-- It is the single place of the items C6 judges: `c6_slice`, the omission branch and the
-- availability checks all read it, so the three agree. Same signature, `CREATE OR REPLACE`
-- keeps its privileges and the guard of 0031 still holds.
CREATE OR REPLACE FUNCTION "c6_turn_items"(p_turn bigint)
RETURNS TABLE (
  context_item_id bigint, tool_call_id bigint, item_ref text, kind text, source_id text,
  source_key text, span_hash text, span_version text, t timestamptz,
  item_evidence_ids bigint[], call_evidence_ids bigint[])
LANGUAGE sql STABLE AS $items$
-- The items C6 judges in a turn: ONE per item_ref (the twin items of a client and a server call
-- count once): the one that declares the most (source id, then source hash), else the lowest id.
-- A synthesized turn (`trace-root`) with no client call has none.
-- The single place of this rule: c6_slice, the omission branch and the availability checks use it.
SELECT DISTINCT ON (y.item_ref) y.*
FROM (
  SELECT ci.id AS context_item_id, ci.tool_call_id, ci.item_ref, ci.kind,
         nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id, ci.source_key,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
         coalesce(tc.started_at, tu.started_at) AS t,
         ci.evidence_ids AS item_evidence_ids, tc.evidence_ids AS call_evidence_ids
  FROM turn tu
  JOIN tool_call tc ON tc.turn_id = tu.id
  JOIN context_item ci ON ci.tool_call_id = tc.id
  WHERE tu.id = p_turn
    AND (tu.method <> 'trace-root'
         OR EXISTS (SELECT 1 FROM tool_call k WHERE k.turn_id = tu.id AND k.side = 'client'))
) y
ORDER BY y.item_ref, (y.source_id IS NULL), (y.span_hash IS NULL), y.context_item_id
$items$;
