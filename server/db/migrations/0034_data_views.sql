CREATE INDEX "index_event_source_idx" ON "index_event" USING btree ("tenant_id","project_id","environment_id","source_id","observed_at","id");
--> statement-breakpoint
-- Data views (M13 T2, core-architecture §2.5): index health and source freshness, computed at read
-- time from the observer events (`index_event`, `source_event`), like the lineage views of 0030:
-- no table, no cache, `security_invoker = on` (RLS applies) and read only for the app role.
-- `chunk_interval` and `source_publication` (0030) are reused as they are; the C4 and C6 rules do
-- not change. `index_event_source_idx` (above) serves the lookups by `source_id`.
--
-- `source_change_lag`: one row per source change (`source_event` that is not a `resync`
-- baseline), with how long the index took to follow it. Window of an event: the change happened
-- between `window_start` and `observed_at` (P5), so a lag is exact only up to the sum of the two
-- windows (`uncertainty_s`).
--   insert/update with a `source_hash` (N2): measurable only if the index declares
--     `ctxflow.source_hash`: some index event of the environment carries one, and the source id
--     has no index history without one. `matched_at` is the change time when the index already
--     held that content at the change (a live chunk of the source whose last event declares the
--     hash, so a revert A -> B -> A waits for the index to go back to A), else the first later
--     index event (not a delete, not a `resync` baseline) with the same `source_id` and hash.
--   delete (any level): the index follows when no chunk of that `source_id` is live; `matched_at`
--     is the delete of the last chunk that was live at the source delete (the change time when
--     none was live). A source with no chunk in the history of the index is not measurable.
--   insert/update without a hash (N1) or against an index without hashes: not measurable
--     (`measurable` false). Never approximated.
-- `matched_at` NULL on a measurable row = still pending (no index event yet).
CREATE VIEW "source_change_lag" WITH (security_invoker = on) AS
SELECT
  s.tenant_id, s.project_id, s.environment_id, s.source_name, s.source_id,
  s.id AS source_event_id, s.op, s.level,
  s.observed_at AS changed_at,
  m.measurable,
  m.matched_at,
  CASE WHEN m.matched_at IS NOT NULL
       THEN greatest(0, extract(epoch FROM m.matched_at - s.observed_at))::float8 END AS lag_s,
  (extract(epoch FROM s.observed_at - coalesce(s.since, s.observed_at - make_interval(secs => s.poll_interval_s), s.observed_at))
   + coalesce(m.index_window_s, 0))::float8 AS uncertainty_s
FROM source_event s
LEFT JOIN (SELECT DISTINCT tenant_id, project_id, environment_id FROM index_event
           WHERE source_hash IS NOT NULL) eh
  ON eh.tenant_id = s.tenant_id AND eh.project_id = s.project_id
 AND eh.environment_id = s.environment_id
LEFT JOIN (SELECT tenant_id, project_id, environment_id, source_id,
                  bool_or(source_hash IS NOT NULL) AS has_hash
           FROM index_event WHERE source_id IS NOT NULL GROUP BY 1, 2, 3, 4) ih
  ON ih.tenant_id = s.tenant_id AND ih.project_id = s.project_id
 AND ih.environment_id = s.environment_id AND ih.source_id = s.source_id
CROSS JOIN LATERAL (
  SELECT
    CASE WHEN s.op = 'delete' THEN d.has_index ELSE h.ok END AS measurable,
    CASE WHEN s.op = 'delete'
         THEN CASE WHEN NOT d.has_index THEN NULL
                   WHEN d.live_n = 0 THEN s.observed_at
                   WHEN d.left_n = 0 THEN d.last_gone END
         WHEN NOT h.ok THEN NULL
         WHEN a.already THEN s.observed_at
         ELSE u.matched_at END AS matched_at,
    CASE WHEN s.op = 'delete' THEN d.gone_window_s
         WHEN a.already THEN 0 ELSE u.window_s END AS index_window_s
  FROM (
    SELECT (s.op <> 'delete' AND s.source_hash IS NOT NULL AND eh.tenant_id IS NOT NULL
            AND (ih.source_id IS NULL OR ih.has_hash)) AS ok
  ) h
  CROSS JOIN LATERAL (
    SELECT (h.ok AND EXISTS (
      SELECT 1
      FROM (SELECT DISTINCT e.index_name, e.chunk_id FROM index_event e
            WHERE e.tenant_id = s.tenant_id AND e.project_id = s.project_id
              AND e.environment_id = s.environment_id AND e.source_id = s.source_id
              AND e.source_hash = s.source_hash AND e.op <> 'delete'
              AND e.observed_at <= s.observed_at) k
      CROSS JOIN LATERAL (
        SELECT p.op, p.source_hash, p.source_id FROM index_event p
        WHERE p.tenant_id = s.tenant_id AND p.project_id = s.project_id
          AND p.environment_id = s.environment_id
          AND p.index_name = k.index_name AND p.chunk_id = k.chunk_id
          AND p.observed_at <= s.observed_at
        ORDER BY p.observed_at DESC, p.id DESC LIMIT 1) p
      WHERE p.op <> 'delete' AND p.source_hash = s.source_hash AND p.source_id = s.source_id)
    ) AS already
  ) a
  LEFT JOIN LATERAL (
    SELECT x.observed_at AS matched_at,
           extract(epoch FROM x.observed_at - coalesce(x.since, x.observed_at - make_interval(secs => x.poll_interval_s), x.observed_at))
             AS window_s
    FROM index_event x
    WHERE h.ok AND NOT a.already
      AND x.tenant_id = s.tenant_id AND x.project_id = s.project_id
      AND x.environment_id = s.environment_id AND x.source_id = s.source_id
      AND x.source_hash = s.source_hash AND x.op <> 'delete' AND NOT x.resync
      AND x.observed_at > s.observed_at
    ORDER BY x.observed_at, x.id LIMIT 1
  ) u ON true
  CROSS JOIN LATERAL (
    SELECT count(*) > 0 AS has_index,
           count(*) FILTER (WHERE c.live)::int AS live_n,
           count(*) FILTER (WHERE c.live AND c.gone_at IS NULL)::int AS left_n,
           max(c.gone_at) FILTER (WHERE c.live) AS last_gone,
           max(c.gone_window_s) FILTER (WHERE c.live) AS gone_window_s
    FROM (
      SELECT k.index_name, k.chunk_id, p.live, g.gone_at, g.gone_window_s
      FROM (SELECT DISTINCT e.index_name, e.chunk_id FROM index_event e
            WHERE s.op = 'delete'
              AND e.tenant_id = s.tenant_id AND e.project_id = s.project_id
              AND e.environment_id = s.environment_id AND e.source_id = s.source_id) k
      CROSS JOIN LATERAL (
        SELECT coalesce((SELECT p.op <> 'delete' FROM index_event p
                         WHERE p.tenant_id = s.tenant_id AND p.project_id = s.project_id
                           AND p.environment_id = s.environment_id
                           AND p.index_name = k.index_name AND p.chunk_id = k.chunk_id
                           AND p.observed_at <= s.observed_at
                         ORDER BY p.observed_at DESC, p.id DESC LIMIT 1), false) AS live
      ) p
      LEFT JOIN LATERAL (
        SELECT q.observed_at AS gone_at,
               extract(epoch FROM q.observed_at - coalesce(q.since, q.observed_at - make_interval(secs => q.poll_interval_s), q.observed_at))
                 AS gone_window_s
        FROM index_event q
        WHERE p.live AND q.tenant_id = s.tenant_id AND q.project_id = s.project_id
          AND q.environment_id = s.environment_id
          AND q.index_name = k.index_name AND q.chunk_id = k.chunk_id
          AND q.op = 'delete' AND q.observed_at > s.observed_at
        ORDER BY q.observed_at, q.id LIMIT 1
      ) g ON true
    ) c
  ) d
) m
WHERE NOT s.resync;
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "source_change_lag" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "source_change_lag" TO ctxflow_app;
--> statement-breakpoint
-- Guard: the view runs with the privileges of its caller (RLS applies) and is read only; the
-- index of the lookups by source id exists.
DO $$
DECLARE
  v text;
BEGIN
  FOREACH v IN ARRAY ARRAY['source_change_lag'] LOOP
    IF NOT EXISTS (
      SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      WHERE n.nspname = 'public' AND c.relname = v AND c.relkind = 'v'
        AND 'security_invoker=on' = ANY (c.reloptions)) THEN
      RAISE EXCEPTION '%: view without security_invoker', v;
    END IF;
    IF NOT has_table_privilege('ctxflow_app', v, 'SELECT')
       OR has_table_privilege('ctxflow_app', v, 'INSERT')
       OR has_table_privilege('ctxflow_app', v, 'UPDATE')
       OR has_table_privilege('ctxflow_app', v, 'DELETE') THEN
      RAISE EXCEPTION '%: the view must be SELECT-only for ctxflow_app', v;
    END IF;
  END LOOP;
  IF to_regclass('public.index_event_source_idx') IS NULL THEN
    RAISE EXCEPTION 'index_event_source_idx is missing';
  END IF;
END $$;
