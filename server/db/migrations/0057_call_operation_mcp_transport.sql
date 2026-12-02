-- 6-2 review: an HTTP call under the client side of an MCP call is its JSON-RPC transport
-- (`mcp_transport`, set by the replay of the chain: new `otel-client` version). The `tool_failed`
-- omission names a call with no name "Unnamed tool call" (R5), never "unknown", and a named side
-- of a pair wins over an unnamed one. The view is the one of 0053 with those two changes
-- (CREATE OR REPLACE keeps its owner and grants).
ALTER TABLE "call_operation" ADD COLUMN "mcp_transport" boolean DEFAULT false NOT NULL;
--> statement-breakpoint
CREATE OR REPLACE VIEW "omission" WITH (security_invoker = on) AS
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
         -- Same tool definition as `tool_failed` below (a kind NULL row is a tool).
         coalesce(bool_or(coalesce(c.kind, 'tool') = 'tool' OR (c.kind = 'retrieval' AND c.tool_name <> 'retrieval')), false) AS has_action,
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
       format('%s ended with status error (%s side)', CASE WHEN x.tool_name = 'unknown' THEN 'Unnamed tool call' ELSE 'Tool call ' || x.tool_name END, x.sides),
       x.call_ids, '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids) e
             UNION SELECT e FROM tool_call c2, unnest(c2.evidence_ids) e
             WHERE c2.id = ANY (x.call_ids) ORDER BY e),
       'high'
FROM turn t
CROSS JOIN LATERAL (
  -- One logical call (a client and server pair is one), all its rows together: whether it is a
  -- tool call is decided on the call, not on each row, so a pair whose failing row is a generic
  -- `retrieval` span still fails the tool call its client row names.
  SELECT CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END AS subject,
         (array_agg(c.tool_name ORDER BY (c.tool_name = 'unknown'), (coalesce(c.kind, 'tool') = 'tool' OR (c.kind = 'retrieval' AND c.tool_name <> 'retrieval')) DESC, (c.side = 'server') DESC, c.id))[1] AS tool_name,
         string_agg(DISTINCT c.side, ' and ' ORDER BY c.side) FILTER (WHERE c.status = 'error') AS sides,
         array_agg(c.id ORDER BY c.id)::bigint[] AS call_ids
  FROM tool_call c
  WHERE c.turn_id = t.id
  GROUP BY CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END
  -- The one definition of a tool call (`isToolCall`, server/analytics/slice.ts): kind `tool`, or a
  -- retrieval with a name of its own (a native or MCP tool that returns items). The literal
  -- 'retrieval' is `RETRIEVAL_SPAN` (server/semconv/generated.ts), the name the adapters give the
  -- generic retriever span of a framework; `rerank` is neither.
  HAVING bool_or(c.status = 'error')
     AND bool_or(coalesce(c.kind, 'tool') = 'tool' OR (c.kind = 'retrieval' AND c.tool_name <> 'retrieval'))
) x
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'retrieval_failed', x.subject, 'retrieval_error',
       format('Retrieval %s ended with status error (%s side)', x.tool_name, x.sides),
       x.call_ids, '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids) e
             UNION SELECT e FROM tool_call c2, unnest(c2.evidence_ids) e
             WHERE c2.id = ANY (x.call_ids) ORDER BY e),
       'high'
FROM turn t
CROSS JOIN LATERAL (
  -- A failed logical call that is no tool call: the generic `retrieval` span of a framework or a
  -- `rerank`. Same grouping as `tool_failed`, so a call is in one of the two kinds, never both.
  SELECT CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END AS subject,
         (array_agg(c.tool_name ORDER BY (c.side = 'server') DESC, c.id))[1] AS tool_name,
         string_agg(DISTINCT c.side, ' and ' ORDER BY c.side) FILTER (WHERE c.status = 'error') AS sides,
         array_agg(c.id ORDER BY c.id)::bigint[] AS call_ids
  FROM tool_call c
  WHERE c.turn_id = t.id
  GROUP BY CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END
  HAVING bool_or(c.status = 'error')
     AND NOT bool_or(coalesce(c.kind, 'tool') = 'tool' OR (c.kind = 'retrieval' AND c.tool_name <> 'retrieval'))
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
         env_has_s10(t.tenant_id, t.project_id, t.environment_id, x.kind) AS has_s10
  FROM environment_signal es
  WHERE es.tenant_id = t.tenant_id AND es.project_id = t.project_id
    AND es.environment_id = t.environment_id AND es.signal IN ('S9', 'S10')
) s
CROSS JOIN LATERAL lineage_verdict(t.tenant_id, t.project_id, t.environment_id, x.kind,
  x.item_ref, x.source_id, x.source_key, x.span_hash, x.span_version, x.t,
  s.has_s9, s.has_s10) v
WHERE v.source_state = 'stale';
