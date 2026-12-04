-- 7-4: freshness of a version at the time of a read, and the inputs a failed step did not pass on.
-- Two objects, both additive, no table is altered: the function `artifact_state_at` and the view
-- `step_omission`. Nothing of the hot path changes (`lineage_verdict`, `c6_slice`,
-- `context_item_resolved`, `omission` and the metric views are not touched). Both join by the full
-- chain key in every base table, are SECURITY INVOKER and read-only for the app.
--
-- `artifact_state_at`: the rule of the `cur` of C6 (0061) for any artifact kind, without poll windows.
-- A write of an artifact is a state event (`index_event` of a chunk, `source_event` of a document or a
-- record, `origin = 'pipeline'`, deletes included, any writer) or the output edge of a step (at the end
-- of the step, else its start). `t_q` is the read time at the 1 ms floor of 0061. With `W` the writes
-- `<= t_q` and `last_v` the last write of the node's version in `W`:
--   no `t`                                                       unknown  no_retrieval_time
--   no version (plain value, version unknown)                    unknown  no_version
--   no write of the version in `W`                               unknown  not_written_before_read
--   a delete at or after `last_v`                                stale    deleted
--   a write after `last_v` of another comparable version         stale    newer_version
--   another version at or after `last_v` that is unknown, not
--     comparable or written at the same instant                  unknown  unclear_later_write
--   otherwise                                                    current  latest_at_read
-- Comparable: both `v:` labels or both `h:` hashes (plain sha256 since 0046; `hashes_comparable` is
-- gone); a label against a hash is not. `newer_step_id` is the
-- earliest step that outputs the newer version after `last_v` and by the read, from `artifact_edge`; null when no edge says it.
-- EXPLAIN ANALYZE (AC15), 10 000 steps and their edges in one environment, as `ctxflow_app` with RLS on:
--   artifact_state_at over 200 chunk and document nodes: execution 5.3 ms (planning 0.04 ms).
--   chain gaps (`step_omission` of the steps of two runs): execution 1.8 ms, planning 5.7 ms; the seed
--     has no failed step, so the timing is of the empty case.
CREATE OR REPLACE FUNCTION "artifact_state_at"(
  p_tenant text, p_project text, p_environment text,
  p_artifact_ids bigint[], p_version_ids bigint[], p_t timestamptz)
RETURNS TABLE (
  artifact_id bigint, artifact_version_id bigint, state text, reason text,
  newer_version_id bigint, newer_at timestamptz, newer_step_id bigint)
LANGUAGE sql STABLE SECURITY INVOKER AS $state$
WITH tq AS (
  SELECT date_trunc('milliseconds', p_t) + interval '999 microseconds' AS t_q
), nodes AS (
  SELECT a.id AS artifact_id, a.kind, a.artifact_ref, nv.id AS version_id, nv.version_key, n.o,
         (p_t IS NOT NULL AND nv.version_key IS NOT NULL AND nv.version_key <> '' AND a.kind <> '') AS judged
  FROM unnest(p_artifact_ids, p_version_ids) WITH ORDINALITY AS n(a, v, o)
  JOIN artifact a ON a.tenant_id = p_tenant AND a.project_id = p_project
                 AND a.environment_id = p_environment AND a.id = n.a
  LEFT JOIN artifact_version nv ON nv.tenant_id = p_tenant AND nv.project_id = p_project
                               AND nv.environment_id = p_environment AND nv.artifact_id = a.id
                               AND nv.id = n.v
)
SELECT nd.artifact_id, nd.version_id,
       CASE WHEN p_t IS NULL OR NOT nd.judged OR x.last_v IS NULL THEN 'unknown'
            WHEN x.del_at IS NOT NULL OR x.newer_at IS NOT NULL THEN 'stale'
            WHEN coalesce(x.unclear, false) THEN 'unknown'
            ELSE 'current' END,
       CASE WHEN p_t IS NULL THEN 'no_retrieval_time'
            WHEN NOT nd.judged THEN 'no_version'
            WHEN x.last_v IS NULL THEN 'not_written_before_read'
            WHEN x.del_at IS NOT NULL THEN 'deleted'
            WHEN x.newer_at IS NOT NULL THEN 'newer_version'
            WHEN coalesce(x.unclear, false) THEN 'unclear_later_write'
            ELSE 'latest_at_read' END,
       CASE WHEN x.del_at IS NULL THEN nvv.id END,
       CASE WHEN x.del_at IS NOT NULL THEN x.del_at ELSE x.newer_at END,
       ns.step_id
FROM nodes nd
CROSS JOIN tq
LEFT JOIN LATERAL (
  WITH w AS (
    SELECT (e.op = 'delete') AS is_delete, e.observed_at AS at, e.id AS ord,
           CASE WHEN e.text_hash IS NOT NULL THEN 'h:' || e.text_hash ELSE '' END AS version_key
    FROM index_event e
    WHERE nd.judged AND nd.kind = 'chunk'
      AND e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_environment
      AND e.chunk_id = nd.artifact_ref AND e.origin = 'pipeline' AND e.observed_at <= tq.t_q
    UNION ALL
    SELECT (s.op = 'delete'), s.observed_at, s.id,
           CASE WHEN s.version IS NOT NULL THEN 'v:' || s.version
                WHEN s.source_hash IS NOT NULL THEN 'h:' || s.source_hash
                ELSE '' END
    FROM source_event s
    WHERE nd.judged AND nd.kind IN ('document', 'record')
      AND s.tenant_id = p_tenant AND s.project_id = p_project AND s.environment_id = p_environment
      AND s.kind = nd.kind AND s.source_id = nd.artifact_ref AND s.origin = 'pipeline'
      AND s.observed_at <= tq.t_q
    UNION ALL
    SELECT false, coalesce(st.ended_at, st.started_at), ed.id, ov.version_key
    FROM artifact_version ov
    JOIN artifact_edge ed ON ed.tenant_id = p_tenant AND ed.project_id = p_project
                         AND ed.environment_id = p_environment AND ed.output_version_id = ov.id
                         AND ed.input_version_id IS NULL AND ed.step_id IS NOT NULL
    JOIN step st ON st.tenant_id = p_tenant AND st.project_id = p_project
                AND st.environment_id = p_environment AND st.id = ed.step_id
    WHERE nd.judged AND ov.tenant_id = p_tenant AND ov.project_id = p_project
      AND ov.environment_id = p_environment AND ov.artifact_id = nd.artifact_id
      AND coalesce(st.ended_at, st.started_at) <= tq.t_q
  ), lv AS (
    SELECT max(w.at) AS last_v FROM w WHERE NOT w.is_delete AND w.version_key = nd.version_key
  ), cls AS (
    SELECT w.at, w.ord, w.version_key,
           CASE WHEN w.is_delete THEN 'delete'
                WHEN w.version_key = nd.version_key THEN 'same'
                WHEN w.version_key <> ''
                     AND left(nd.version_key, 2) = left(w.version_key, 2)
                  THEN 'known'
                ELSE 'unclear' END AS cls
    FROM w
  )
  SELECT lv.last_v,
         min(c.at) FILTER (WHERE c.cls = 'delete' AND c.at >= lv.last_v) AS del_at,
         min(c.at) FILTER (WHERE c.cls = 'known' AND c.at > lv.last_v) AS newer_at,
         (array_agg(c.version_key ORDER BY c.at, c.ord)
            FILTER (WHERE c.cls = 'known' AND c.at > lv.last_v))[1] AS newer_key,
         bool_or((c.cls = 'unclear' AND c.at >= lv.last_v) OR (c.cls = 'known' AND c.at = lv.last_v)) AS unclear
  FROM lv LEFT JOIN cls c ON true
  GROUP BY lv.last_v
) x ON true
LEFT JOIN artifact_version nvv ON nvv.tenant_id = p_tenant AND nvv.project_id = p_project
                              AND nvv.environment_id = p_environment AND nvv.artifact_id = nd.artifact_id
                              AND nvv.version_key = x.newer_key AND x.del_at IS NULL
LEFT JOIN LATERAL (
  SELECT ed.step_id
  FROM artifact_edge ed
  JOIN step st ON st.tenant_id = p_tenant AND st.project_id = p_project
              AND st.environment_id = p_environment AND st.id = ed.step_id
  WHERE nvv.id IS NOT NULL
    AND coalesce(st.ended_at, st.started_at) > x.last_v AND coalesce(st.ended_at, st.started_at) <= tq.t_q
    AND ed.tenant_id = p_tenant AND ed.project_id = p_project AND ed.environment_id = p_environment
    AND ed.output_version_id = nvv.id AND ed.input_version_id IS NULL AND ed.step_id IS NOT NULL
  ORDER BY coalesce(st.ended_at, st.started_at), ed.id
  LIMIT 1
) ns ON true
ORDER BY nd.o
$state$;
--> statement-breakpoint
-- The inputs of a failed step that did not get through (7-4 §3): one row per (step, input) when the
-- step failed and no later attempt took over (`step_superseded`), no pair row of the step joins the
-- input to an output, and no later step of the same name and pipeline (both null counts as the same)
-- that ended `ok` took the same input. The input is read from `artifact_edge_resolved`: a plain value
-- that matches no declared artifact stays plain (`input_plain_match` says how it matched). The chain
-- key is in every table, `step_superseded` included.
CREATE OR REPLACE VIEW "step_omission" WITH (security_invoker = on) AS
WITH failed AS (
  SELECT s.tenant_id, s.project_id, s.environment_id, s.id, s.pipeline_id, s.trace_ref, s.name,
         s.started_at
  FROM step s
  WHERE s.status = 'failed'
    AND NOT EXISTS (
      SELECT 1 FROM step_superseded sup
      WHERE sup.tenant_id = s.tenant_id AND sup.project_id = s.project_id
        AND sup.environment_id = s.environment_id AND sup.step_id = s.id)
), entry AS (
  SELECT f.tenant_id, f.project_id, f.environment_id, f.id AS step_id, f.pipeline_id, f.trace_ref,
         f.name, f.started_at, e.input_version_id AS raw_input_version_id,
         r.input_artifact_id, r.input_version_id, r.input_match
  FROM failed f
  JOIN artifact_edge e ON e.tenant_id = f.tenant_id AND e.project_id = f.project_id
                      AND e.environment_id = f.environment_id AND e.step_id = f.id
                      AND e.input_version_id IS NOT NULL AND e.output_version_id IS NULL
  JOIN artifact_edge_resolved r ON r.tenant_id = e.tenant_id AND r.project_id = e.project_id
                               AND r.environment_id = e.environment_id AND r.edge_id = e.id
                               AND r.input_artifact_id IS NOT NULL
), retried AS (
  SELECT s2.tenant_id, s2.project_id, s2.environment_id, s2.name, s2.started_at,
         coalesce(s2.pipeline_id, 0) AS pipeline_key,
         r2.input_artifact_id, coalesce(r2.input_version_id, 0) AS version_key
  FROM step s2
  JOIN artifact_edge_resolved r2 ON r2.tenant_id = s2.tenant_id AND r2.project_id = s2.project_id
                                AND r2.environment_id = s2.environment_id AND r2.step_id = s2.id
                                AND r2.output_artifact_id IS NULL AND r2.input_artifact_id IS NOT NULL
  WHERE s2.status = 'ok'
)
SELECT en.tenant_id, en.project_id, en.environment_id, en.step_id, en.pipeline_id, en.trace_ref,
       en.input_artifact_id, en.input_version_id, en.input_match AS input_plain_match
FROM entry en
WHERE NOT EXISTS (
    SELECT 1 FROM artifact_edge p
    WHERE p.tenant_id = en.tenant_id AND p.project_id = en.project_id
      AND p.environment_id = en.environment_id AND p.step_id = en.step_id
      AND p.input_version_id = en.raw_input_version_id AND p.output_version_id IS NOT NULL)
  AND NOT EXISTS (
    SELECT 1 FROM retried rt
    WHERE rt.tenant_id = en.tenant_id AND rt.project_id = en.project_id
      AND rt.environment_id = en.environment_id AND rt.name = en.name
      AND rt.pipeline_key = coalesce(en.pipeline_id, 0)
      AND rt.input_artifact_id = en.input_artifact_id
      AND rt.version_key = coalesce(en.input_version_id, 0)
      AND rt.started_at > en.started_at);
--> statement-breakpoint
REVOKE ALL ON "step_omission" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "step_omission" TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "artifact_state_at"(text, text, text, bigint[], bigint[], timestamptz) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "artifact_state_at"(text, text, text, bigint[], bigint[], timestamptz) TO ctxflow_app;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relname = 'step_omission' AND c.relkind = 'v'
      AND 'security_invoker=on' = ANY (c.reloptions)) THEN
    RAISE EXCEPTION 'step_omission: view without security_invoker';
  END IF;
  IF NOT has_table_privilege('ctxflow_app', 'public.step_omission', 'SELECT')
     OR has_table_privilege('ctxflow_app', 'public.step_omission', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.step_omission', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.step_omission', 'DELETE') THEN
    RAISE EXCEPTION 'step_omission: the view must be SELECT-only for ctxflow_app';
  END IF;
  IF EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
             WHERE n.nspname = 'public' AND p.proname = 'artifact_state_at' AND p.prosecdef) THEN
    RAISE EXCEPTION 'artifact_state_at: must be SECURITY INVOKER';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                 WHERE n.nspname = 'public' AND p.proname = 'artifact_state_at'
                   AND has_function_privilege('ctxflow_app', p.oid, 'EXECUTE')) THEN
    RAISE EXCEPTION 'artifact_state_at: ctxflow_app cannot execute it';
  END IF;
END $$;
