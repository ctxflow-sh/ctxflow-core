-- 7-3 review: `step_omission` keeps the full chain key (tenant, project, environment) on every table it reads.
-- 0068 joined `artifact_version cv` to `ra` by `artifact_id` alone; 0068 is already applied in some databases, so
-- this migration replaces the view with the same rows, columns and grants (CREATE OR REPLACE keeps them) and
-- the only change is `cv` carrying the key of `ra`.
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
  -- A later `ok` step of the same name and pipeline took the same resolved input, found from the input
  -- side: (a) an edge whose raw input is the input of the edge or its resolved version (both resolve
  -- to the same pair, a version of a typed artifact resolves to itself)
  AND NOT EXISTS (
    SELECT 1
    FROM artifact_edge e2
    JOIN step s2 ON s2.tenant_id = e2.tenant_id AND s2.project_id = e2.project_id
                AND s2.environment_id = e2.environment_id AND s2.id = e2.step_id
    WHERE e2.tenant_id = f.tenant_id AND e2.project_id = f.project_id AND e2.environment_id = f.environment_id
      AND e2.input_version_id IN (e.input_version_id, r.version_id) AND e2.output_version_id IS NULL
      AND s2.status = 'ok' AND s2.name = f.name AND s2.started_at > f.started_at
      AND (s2.pipeline_id = f.pipeline_id OR (s2.pipeline_id IS NULL AND f.pipeline_id IS NULL)))
  -- (b) an edge whose raw input is a plain value that matches by kind the resolved artifact: the plain
  -- versions that can match it (plain artifacts that share its ref or the hash of one of its versions)
  -- are listed first, then their input edges are read by `artifact_edge_input_idx`
  AND NOT EXISTS (
    SELECT 1
    FROM (
      SELECT ARRAY(
        SELECT pv.id
        FROM artifact ra
        JOIN artifact pa ON pa.tenant_id = ra.tenant_id AND pa.project_id = ra.project_id
                        AND pa.environment_id = ra.environment_id AND pa.kind = ''
                        AND pa.artifact_ref = ra.artifact_ref
        JOIN artifact_version pv ON pv.tenant_id = pa.tenant_id AND pv.project_id = pa.project_id
                                AND pv.environment_id = pa.environment_id AND pv.artifact_id = pa.id
        WHERE ra.tenant_id = f.tenant_id AND ra.project_id = f.project_id
          AND ra.environment_id = f.environment_id AND ra.id = r.artifact_id AND ra.kind <> ''
        UNION ALL
        SELECT pv.id
        FROM artifact ra
        JOIN artifact_version cv ON cv.tenant_id = ra.tenant_id AND cv.project_id = ra.project_id
                                AND cv.environment_id = ra.environment_id AND cv.artifact_id = ra.id
                                AND cv.hash IS NOT NULL
        JOIN artifact pa ON pa.tenant_id = ra.tenant_id AND pa.project_id = ra.project_id
                        AND pa.environment_id = ra.environment_id AND pa.kind = ''
                        AND pa.artifact_ref = cv.hash
        JOIN artifact_version pv ON pv.tenant_id = pa.tenant_id AND pv.project_id = pa.project_id
                                AND pv.environment_id = pa.environment_id AND pv.artifact_id = pa.id
        WHERE ra.tenant_id = f.tenant_id AND ra.project_id = f.project_id
          AND ra.environment_id = f.environment_id AND ra.id = r.artifact_id AND ra.kind <> '') AS pvs
    ) pl
    JOIN artifact_edge e2 ON e2.tenant_id = f.tenant_id AND e2.project_id = f.project_id
                         AND e2.environment_id = f.environment_id
                         AND e2.input_version_id = ANY (pl.pvs) AND e2.output_version_id IS NULL
    JOIN step s2 ON s2.tenant_id = e2.tenant_id AND s2.project_id = e2.project_id
                AND s2.environment_id = e2.environment_id AND s2.id = e2.step_id
    WHERE s2.status = 'ok' AND s2.name = f.name AND s2.started_at > f.started_at
      AND (s2.pipeline_id = f.pipeline_id OR (s2.pipeline_id IS NULL AND f.pipeline_id IS NULL))
      AND EXISTS (
        SELECT 1 FROM artifact_plain_match im2
        WHERE im2.tenant_id = f.tenant_id AND im2.project_id = f.project_id
          AND im2.environment_id = f.environment_id AND im2.plain_version_id = e2.input_version_id
          AND im2.match = 'kind' AND im2.matched_artifact_id = r.artifact_id
          AND coalesce(im2.matched_version_id, 0) = coalesce(r.version_id, 0)));
