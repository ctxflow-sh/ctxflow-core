-- Never retrieved (M13 T3): the live chunks of the index that no agent retrieved in a range. Read
-- at query time from `chunk_interval` (0030) and `consulted_item` (0022): no table, no cache, no
-- new index. Two functions, `SECURITY INVOKER` (RLS applies) and executable only by the app role,
-- like `c6_slice` (0031).
--
-- A chunk is live at an instant when its last `chunk_interval` row before it is not a delete. It
-- is live IN THE RANGE when one of its live intervals [valid_from, valid_to) crosses
-- [p_from, p_to); a null bound is open. One row per (index_name, chunk_id), with the C1 of its
-- newest live interval (an empty `source_id` is no `source_id`). `in_index_since` is the first
-- event seen of the chunk in the index (an upper bound for a `resync` baseline).
--
-- A chunk is retrieved when some chunk item of the environment has `item_ref = chunk_id` and
-- `retrieved_at` in the range. The id is looked for in every index of the environment, as
-- `context_item` has no index name (as in M12).
CREATE FUNCTION "retrieved_chunk_ref"(
  p_tenant text, p_project text, p_environment text, p_from timestamptz, p_to timestamptz)
RETURNS TABLE (item_ref text)
LANGUAGE sql STABLE AS $r$
SELECT DISTINCT c.item_ref
FROM consulted_item c
WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment
  AND c.kind = 'chunk'
  AND (p_from IS NULL OR c.retrieved_at >= p_from)
  AND (p_to IS NULL OR c.retrieved_at < p_to)
$r$;
--> statement-breakpoint
CREATE FUNCTION "never_retrieved_live_chunk"(
  p_tenant text, p_project text, p_environment text, p_from timestamptz, p_to timestamptz)
RETURNS TABLE (
  index_name text, chunk_id text, source_id text, source_version text,
  in_index_since timestamptz, retrieved boolean)
LANGUAGE sql STABLE AS $n$
WITH ev AS (
  SELECT ci.index_name, ci.chunk_id, ci.deleted, ci.valid_from, ci.valid_to, ci.event_id,
         ci.source_id, ci.source_version,
         min(ci.valid_from) OVER (PARTITION BY ci.index_name, ci.chunk_id) AS first_seen
  FROM chunk_interval ci
  WHERE ci.tenant_id = p_tenant AND ci.project_id = p_project
    AND ci.environment_id = p_environment
), live AS (
  SELECT DISTINCT ON (ev.index_name, ev.chunk_id)
         ev.index_name, ev.chunk_id, nullif(ev.source_id, '') AS source_id,
         nullif(ev.source_version, '') AS source_version, ev.first_seen
  FROM ev
  WHERE NOT ev.deleted
    AND (p_to IS NULL OR ev.valid_from < p_to)
    AND (p_from IS NULL OR ev.valid_to IS NULL OR ev.valid_to > p_from)
  ORDER BY ev.index_name, ev.chunk_id, ev.valid_from DESC, ev.event_id DESC
), seen AS MATERIALIZED (
  SELECT r.item_ref FROM retrieved_chunk_ref(p_tenant, p_project, p_environment, p_from, p_to) r
)
SELECT l.index_name, l.chunk_id, l.source_id, l.source_version, l.first_seen,
       EXISTS (SELECT 1 FROM seen s WHERE s.item_ref = l.chunk_id)
FROM live l
$n$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "never_retrieved_live_chunk"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
  TO ctxflow_app;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "never_retrieved_live_chunk"(text, text, text, timestamptz, timestamptz)
  TO ctxflow_app;
--> statement-breakpoint
-- Guard: functions are SECURITY INVOKER (RLS applies) and only the app role may run them.
DO $$
DECLARE
  f text;
BEGIN
  FOREACH f IN ARRAY ARRAY['retrieved_chunk_ref', 'never_retrieved_live_chunk'] LOOP
    IF EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
               WHERE n.nspname = 'public' AND p.proname = f AND p.prosecdef) THEN
      RAISE EXCEPTION '%: function must be SECURITY INVOKER', f;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                   WHERE n.nspname = 'public' AND p.proname = f
                     AND has_function_privilege('ctxflow_app', p.oid, 'EXECUTE'))
       OR EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                  WHERE n.nspname = 'public' AND p.proname = f
                    AND has_function_privilege('public', p.oid, 'EXECUTE')) THEN
      RAISE EXCEPTION '%: only the app role may execute the function', f;
    END IF;
  END LOOP;
END $$;
