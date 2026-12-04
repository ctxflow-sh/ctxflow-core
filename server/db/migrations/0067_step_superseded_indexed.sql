-- 7-4 AC15: `step_superseded` evaluated per failed step instead of over the whole environment.
-- Same semantics as 0064 (identity = pipeline, name, ordered set of input versions; superseded when
-- the same identity has a greater `attempt`, or both attempts are null and the other started later),
-- same columns, same grants. The old body aggregated the inputs of every step of the environment into
-- a CTE read twice, so a join on one `step_id` still scanned `step` and `artifact_edge` whole. Now only
-- a failed step is a candidate, the same-pipeline same-name steps are filtered by cheap columns
-- (`attempt`, `started_at`) first, and the inputs are read by `artifact_edge_step_idx` for the
-- candidates that pass (`IS NOT DISTINCT FROM`, both sides never null, keeps the planner from hashing
-- the inputs of every step of the environment). The chain key is in every table.
-- The attempts of a step: same pipeline and name, by the chain key.
CREATE INDEX "step_pipeline_name_idx" ON "step" USING btree ("tenant_id","project_id","environment_id","pipeline_id","name");
--> statement-breakpoint
CREATE OR REPLACE VIEW "step_superseded" WITH (security_invoker = on) AS
SELECT a.tenant_id, a.project_id, a.environment_id, a.id AS step_id
FROM step a
WHERE a.status = 'failed'
  AND a.pipeline_id IS NOT NULL
  AND EXISTS (
    SELECT 1
    FROM step b
    WHERE b.tenant_id = a.tenant_id AND b.project_id = a.project_id
      AND b.environment_id = a.environment_id AND b.pipeline_id = a.pipeline_id
      AND b.name = a.name AND b.id <> a.id
      AND ((a.attempt IS NOT NULL AND b.attempt > a.attempt)
           OR (a.attempt IS NULL AND b.attempt IS NULL AND b.started_at > a.started_at))
      AND (SELECT coalesce(array_agg(DISTINCT eb.input_version_id ORDER BY eb.input_version_id)
                           FILTER (WHERE eb.input_version_id IS NOT NULL), '{}'::bigint[])
           FROM artifact_edge eb
           WHERE eb.tenant_id = b.tenant_id AND eb.project_id = b.project_id
             AND eb.environment_id = b.environment_id AND eb.step_id = b.id)
          IS NOT DISTINCT FROM (SELECT coalesce(array_agg(DISTINCT ea.input_version_id ORDER BY ea.input_version_id)
                             FILTER (WHERE ea.input_version_id IS NOT NULL), '{}'::bigint[])
             FROM artifact_edge ea
             WHERE ea.tenant_id = a.tenant_id AND ea.project_id = a.project_id
               AND ea.environment_id = a.environment_id AND ea.step_id = a.id));
--> statement-breakpoint
REVOKE ALL ON "step_superseded" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "step_superseded" TO ctxflow_app;
--> statement-breakpoint
-- `step_omission` (0066) with the same rows and columns, flattened so a filter by `step_id` or
-- `pipeline_id` reaches `step` and `artifact_edge` by index: one failed step, its input edges, and
-- three correlated `NOT EXISTS` (the step was superseded; a pair row of the step; a later `ok` step of
-- the same name and pipeline, both null counts as the same, that took the same resolved input).
-- The old body read the whole `artifact_edge_resolved` and every `ok` step of the environment before
-- the join. The input of an edge is resolved here edge by edge against `artifact_plain_match` (the
-- rule of the input side of `artifact_edge_resolved`: a `kind` match gives the matched artifact and
-- version, else the artifact of the version itself); the view `artifact_edge_resolved` is not touched.
CREATE OR REPLACE VIEW "step_omission" WITH (security_invoker = on) AS
SELECT f.tenant_id, f.project_id, f.environment_id, f.id AS step_id, f.pipeline_id, f.trace_ref,
       r.artifact_id AS input_artifact_id, r.version_id AS input_version_id, r.match AS input_plain_match
FROM step f
JOIN artifact_edge e ON e.tenant_id = f.tenant_id AND e.project_id = f.project_id
                    AND e.environment_id = f.environment_id AND e.step_id = f.id
                    AND e.input_version_id IS NOT NULL AND e.output_version_id IS NULL
CROSS JOIN LATERAL (
  SELECT CASE WHEN im.match = 'kind' THEN im.matched_artifact_id ELSE iv.artifact_id END AS artifact_id,
         CASE WHEN im.match = 'kind' THEN im.matched_version_id ELSE e.input_version_id END AS version_id,
         im.match
  FROM (SELECT 1) one
  LEFT JOIN artifact_version iv ON iv.tenant_id = e.tenant_id AND iv.project_id = e.project_id
                               AND iv.environment_id = e.environment_id AND iv.id = e.input_version_id
  LEFT JOIN artifact_plain_match im ON im.tenant_id = e.tenant_id AND im.project_id = e.project_id
                                   AND im.environment_id = e.environment_id
                                   AND im.plain_version_id = e.input_version_id
) r
WHERE f.status = 'failed'
  AND r.artifact_id IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM step_superseded sup
    WHERE sup.tenant_id = f.tenant_id AND sup.project_id = f.project_id
      AND sup.environment_id = f.environment_id AND sup.step_id = f.id)
  AND NOT EXISTS (
    SELECT 1 FROM artifact_edge p
    WHERE p.tenant_id = f.tenant_id AND p.project_id = f.project_id
      AND p.environment_id = f.environment_id AND p.step_id = f.id
      AND p.input_version_id = e.input_version_id AND p.output_version_id IS NOT NULL)
  AND NOT EXISTS (
    SELECT 1
    FROM step s2
    JOIN artifact_edge e2 ON e2.tenant_id = s2.tenant_id AND e2.project_id = s2.project_id
                         AND e2.environment_id = s2.environment_id AND e2.step_id = s2.id
                         AND e2.input_version_id IS NOT NULL AND e2.output_version_id IS NULL
    CROSS JOIN LATERAL (
      SELECT CASE WHEN im2.match = 'kind' THEN im2.matched_artifact_id ELSE iv2.artifact_id END AS artifact_id,
             CASE WHEN im2.match = 'kind' THEN im2.matched_version_id ELSE e2.input_version_id END AS version_id
      FROM (SELECT 1) one
      LEFT JOIN artifact_version iv2 ON iv2.tenant_id = e2.tenant_id AND iv2.project_id = e2.project_id
                                    AND iv2.environment_id = e2.environment_id AND iv2.id = e2.input_version_id
      LEFT JOIN artifact_plain_match im2 ON im2.tenant_id = e2.tenant_id AND im2.project_id = e2.project_id
                                        AND im2.environment_id = e2.environment_id
                                        AND im2.plain_version_id = e2.input_version_id
    ) r2
    WHERE s2.tenant_id = f.tenant_id AND s2.project_id = f.project_id
      AND s2.environment_id = f.environment_id AND s2.status = 'ok' AND s2.name = f.name
      AND (s2.pipeline_id = f.pipeline_id OR (s2.pipeline_id IS NULL AND f.pipeline_id IS NULL))
      AND s2.started_at > f.started_at
      AND r2.artifact_id = r.artifact_id
      AND coalesce(r2.version_id, 0) = coalesce(r.version_id, 0));
--> statement-breakpoint
REVOKE ALL ON "step_omission" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "step_omission" TO ctxflow_app;
