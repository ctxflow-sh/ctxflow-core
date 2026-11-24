-- Never retrieved (M13 T3): the live chunks of the index that no agent retrieved in a range. Read
-- at query time from `chunk_interval` (0030) and `consulted_item` (0022): no table, no cache, no
-- new index. Three functions, `SECURITY INVOKER` (RLS applies) and executable only by the app role,
-- like `c6_slice` (0031).
--
-- A chunk is live at an instant when its last `chunk_interval` row before it is not a delete. It
-- is live IN THE RANGE when one of its live intervals [valid_from, valid_to) crosses
-- [p_from, p_to); a null bound is open. One row per (index_name, chunk_id), with the C1 of its
-- newest live interval (an empty `source_id` is no `source_id`); `in_index_since` is the start of its
-- current live stretch (see `live_chunk_in_range`).
--
-- A chunk is retrieved when some chunk item of the environment has `item_ref = chunk_id` and
-- `retrieved_at` in the range. The id is looked for in every index of the environment, as
-- `context_item` has no index name (as in M12). A document (a C1 `source_id`) is retrieved when a
-- retrieved item declares it (`retrieved_source_ref`).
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
CREATE FUNCTION "retrieved_source_ref"(
  p_tenant text, p_project text, p_environment text, p_from timestamptz, p_to timestamptz)
RETURNS TABLE (source_id text)
LANGUAGE sql STABLE AS $s$
SELECT DISTINCT c.source_id
FROM consulted_item c
WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment
  AND c.source_id IS NOT NULL
  AND (p_from IS NULL OR c.retrieved_at >= p_from)
  AND (p_to IS NULL OR c.retrieved_at < p_to)
$s$;
--> statement-breakpoint
-- `in_index_since` is the start of the current live stretch: the first event after the last delete
-- that precedes the newest live interval (a delete and a re-insert start a new stretch). An empty
-- interval (insert and delete at the same instant) was never live and is left out.
CREATE FUNCTION "live_chunk_in_range"(
  p_tenant text, p_project text, p_environment text, p_from timestamptz, p_to timestamptz)
RETURNS TABLE (
  index_name text, chunk_id text, source_id text, source_version text,
  in_index_since timestamptz)
LANGUAGE sql STABLE AS $n$
WITH ev0 AS (
  SELECT ci.index_name, ci.chunk_id, ci.deleted, ci.valid_from, ci.valid_to, ci.event_id,
         ci.source_id, ci.source_version,
         max(ci.valid_from) FILTER (WHERE ci.deleted) OVER (
           PARTITION BY ci.index_name, ci.chunk_id ORDER BY ci.valid_from, ci.event_id
         ) AS last_delete
  FROM chunk_interval ci
  WHERE ci.tenant_id = p_tenant AND ci.project_id = p_project
    AND ci.environment_id = p_environment
), ev AS (
  SELECT ev0.*,
         min(ev0.valid_from) FILTER (WHERE NOT ev0.deleted) OVER (
           PARTITION BY ev0.index_name, ev0.chunk_id, ev0.last_delete) AS stretch_start
  FROM ev0
)
SELECT DISTINCT ON (ev.index_name, ev.chunk_id)
       ev.index_name, ev.chunk_id, nullif(ev.source_id, ''),
       nullif(ev.source_version, ''), ev.stretch_start
FROM ev
WHERE NOT ev.deleted
  AND (ev.valid_to IS NULL OR ev.valid_to > ev.valid_from)
  AND (p_to IS NULL OR ev.valid_from < p_to)
  AND (p_from IS NULL OR ev.valid_to IS NULL OR ev.valid_to > p_from)
ORDER BY ev.index_name, ev.chunk_id, ev.valid_from DESC, ev.event_id DESC
$n$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "retrieved_source_ref"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "live_chunk_in_range"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
  TO ctxflow_app;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "retrieved_source_ref"(text, text, text, timestamptz, timestamptz)
  TO ctxflow_app;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "live_chunk_in_range"(text, text, text, timestamptz, timestamptz)
  TO ctxflow_app;
--> statement-breakpoint
-- Guard: functions are SECURITY INVOKER (RLS applies) and only the app role may run them.
DO $$
DECLARE
  f text;
BEGIN
  FOREACH f IN ARRAY ARRAY['retrieved_chunk_ref', 'retrieved_source_ref', 'live_chunk_in_range'] LOOP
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
