-- `artifact_version_live`: the next event of an artifact in a namespace is ordered by the time and,
-- on a tie, by the id of the ledger event (not by the id of the row, which follows the insertion
-- order), so an incremental run and a rebuild give the same `valid_to`. Same columns as 0062.
CREATE OR REPLACE VIEW "artifact_version_live" WITH (security_invoker = on) AS
WITH events AS (
  SELECT e.tenant_id, e.project_id, e.environment_id, 'chunk'::text AS kind,
         e.chunk_id AS artifact_ref, e.index_name AS namespace, e.op, e.observed_at, e.event_id,
         CASE WHEN e.text_hash IS NOT NULL THEN 'h:' || e.text_hash ELSE '' END AS version_key
  FROM index_event e
  WHERE e.origin = 'pipeline'
  UNION ALL
  SELECT s.tenant_id, s.project_id, s.environment_id, s.kind,
         s.source_id, s.source_name, s.op, s.observed_at, s.event_id,
         CASE WHEN s.version IS NOT NULL THEN 'v:' || s.version
              WHEN s.source_hash IS NOT NULL THEN 'h:' || s.source_hash
              ELSE '' END
  FROM source_event s
  WHERE s.origin = 'pipeline'
), spans AS (
  SELECT ev.*, lead(ev.observed_at) OVER (
    PARTITION BY ev.tenant_id, ev.project_id, ev.environment_id, ev.kind, ev.artifact_ref,
                 ev.namespace
    ORDER BY ev.observed_at, ev.event_id COLLATE "C") AS valid_to
  FROM events ev
)
SELECT sp.tenant_id, sp.project_id, sp.environment_id, a.id AS artifact_id, sp.kind,
       sp.artifact_ref, sp.namespace, v.id AS artifact_version_id, v.hash,
       sp.observed_at AS valid_from, sp.valid_to
FROM spans sp
JOIN artifact a ON a.tenant_id = sp.tenant_id AND a.project_id = sp.project_id
               AND a.environment_id = sp.environment_id AND a.kind = sp.kind
               AND a.artifact_ref = sp.artifact_ref
JOIN artifact_version v ON v.tenant_id = a.tenant_id AND v.project_id = a.project_id
                       AND v.environment_id = a.environment_id AND v.artifact_id = a.id
                       AND v.version_key = sp.version_key
WHERE sp.op <> 'delete';
