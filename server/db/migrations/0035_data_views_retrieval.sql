-- Never retrieved (M13 T3): the live chunks of the index that no agent retrieved in a range. Read
-- at query time from `chunk_interval` (0030) and `consulted_item` (0022): no table, no cache, no
-- new index. Two functions, `SECURITY INVOKER` (RLS applies) and executable only by the app role,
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
-- retrieved item declares it (`retrieved_chunk_ref` returns both, from one read).
CREATE FUNCTION "retrieved_chunk_ref"(
  p_tenant text, p_project text, p_environment text, p_from timestamptz, p_to timestamptz)
RETURNS TABLE (item_ref text, source_id text)
LANGUAGE sql STABLE AS $r$
SELECT DISTINCT c.item_ref, c.source_id
FROM consulted_item c
WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment
  AND c.kind = 'chunk'
  AND (p_from IS NULL OR c.retrieved_at >= p_from)
  AND (p_to IS NULL OR c.retrieved_at < p_to)
$r$;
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
  -- One pass over the order of `chunk_interval` (partition by chunk, time and id). An event starts
  -- a live stretch when it is not a delete and the event before it (if any) is a delete. `q`:
  -- the interval is live, not empty, and crosses the range.
  SELECT ci.index_name, ci.chunk_id, ci.valid_from, ci.event_id,
         ci.source_id, ci.source_version,
         CASE WHEN NOT ci.deleted AND coalesce(lag(ci.deleted) OVER w, true)
              THEN ci.valid_from END AS stretch_mark,
         (NOT ci.deleted
          AND (ci.valid_to IS NULL OR ci.valid_to > ci.valid_from)
          AND (p_to IS NULL OR ci.valid_from < p_to)
          AND (p_from IS NULL OR ci.valid_to IS NULL OR ci.valid_to > p_from)) AS q
  FROM chunk_interval ci
  WHERE ci.tenant_id = p_tenant AND ci.project_id = p_project
    AND ci.environment_id = p_environment
  WINDOW w AS (PARTITION BY ci.index_name, ci.chunk_id ORDER BY ci.valid_from, ci.event_id)
), ev AS (
  -- The newest qualifying interval of a chunk is the one with no qualifying interval after it.
  SELECT ev0.*,
         max(ev0.stretch_mark) OVER w AS stretch_start,
         coalesce(bool_or(ev0.q) OVER (w ROWS BETWEEN 1 FOLLOWING AND UNBOUNDED FOLLOWING), false)
           AS later_q
  FROM ev0
  WINDOW w AS (PARTITION BY ev0.index_name, ev0.chunk_id ORDER BY ev0.valid_from, ev0.event_id)
)
SELECT ev.index_name, ev.chunk_id, nullif(ev.source_id, ''),
       nullif(ev.source_version, ''), ev.stretch_start
FROM ev
WHERE ev.q AND NOT ev.later_q
$n$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "live_chunk_in_range"(text, text, text, timestamptz, timestamptz)
  FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "retrieved_chunk_ref"(text, text, text, timestamptz, timestamptz)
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
  FOREACH f IN ARRAY ARRAY['retrieved_chunk_ref', 'live_chunk_in_range'] LOOP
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
