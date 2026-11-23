CREATE INDEX "index_event_chunk_only_idx" ON "index_event" USING btree ("tenant_id","project_id","environment_id","chunk_id","observed_at","id");--> statement-breakpoint
CREATE INDEX "source_event_source_only_idx" ON "source_event" USING btree ("tenant_id","project_id","environment_id","source_id","observed_at","id");
--> statement-breakpoint
-- Lineage views (M12 T1-T3, core-architecture §4.3): C4 (is the chunk in the index at t) and C6
-- (is the source of the chunk still the published one at t), computed at read time from the
-- observer events (`index_event`, `source_event`) and the retrieval (`context_item`). No table, no
-- cache: an event that arrives late changes the verdict of the next query. `security_invoker = on`
-- and read only for the app role, like 0024/0025.
--
-- t = `tool_call.started_at` of the call that returned the item, else `turn.started_at`.
-- Window of an event (P5): the change happened between `since` and `observed_at`; without `since`
-- it is `observed_at - poll_interval_s`; without both, the instant `observed_at`. An event is
-- valid from `observed_at`; a `resync` event is a baseline: `observed_at` is only an upper bound
-- of the change and `since` is unknown. Never inferred: before the first observation, `unknown`.
--
-- `chunk_interval` / `source_publication`: one row per event (= per transition) with the next
-- event of the same key as `valid_to`. A delete is a row (`deleted`), so A -> B -> A and delete +
-- re-insert give distinct intervals. The window functions partition by the lookup key, so a
-- filter on the chunk or on the source is pushed into the window and the cost follows the history
-- of that key, never the whole table (indexes `*_only_idx` above).
CREATE VIEW "chunk_interval" WITH (security_invoker = on) AS
SELECT e.tenant_id, e.project_id, e.environment_id, e.index_name, e.chunk_id,
       e.id AS event_id,
       e.op,
       (e.op = 'delete') AS deleted,
       e.observed_at AS valid_from,
       e.since AS valid_from_since,
       coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s), e.observed_at)
         AS window_start,
       e.poll_interval_s,
       lead(e.observed_at) OVER w AS valid_to,
       lead(e.id) OVER w AS closed_by_event_id,
       CASE lead(e.op) OVER w WHEN 'delete' THEN 'delete' WHEN 'insert' THEN 'update'
            WHEN 'update' THEN 'update' END AS close_reason,
       e.version, e.text_hash,
       e.source_id, e.source_version, e.source_hash, e.id_mode, e.chunker_version, e.embed_model,
       e.resync, e.level, e.evidence_ids
FROM index_event e
WINDOW w AS (PARTITION BY e.tenant_id, e.project_id, e.environment_id, e.index_name, e.chunk_id
             ORDER BY e.observed_at, e.id);
--> statement-breakpoint
CREATE VIEW "source_publication" WITH (security_invoker = on) AS
SELECT e.tenant_id, e.project_id, e.environment_id, e.source_name, e.source_id,
       e.id AS event_id,
       e.op,
       (e.op = 'delete') AS deleted,
       e.observed_at AS valid_from,
       e.since AS valid_from_since,
       coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s), e.observed_at)
         AS window_start,
       e.poll_interval_s,
       lead(e.observed_at) OVER w AS valid_to,
       lead(e.id) OVER w AS closed_by_event_id,
       CASE lead(e.op) OVER w WHEN 'delete' THEN 'delete' WHEN 'insert' THEN 'update'
            WHEN 'update' THEN 'update' END AS close_reason,
       e.version, e.source_hash, e.etag, e.level, e.resync, e.evidence_ids
FROM source_event e
WINDOW w AS (PARTITION BY e.tenant_id, e.project_id, e.environment_id, e.source_name, e.source_id
             ORDER BY e.observed_at, e.id);
--> statement-breakpoint
-- One row per context item. Two lookups per item, both by index (`*_only_idx`):
--   `c4`: the chunk in every index (`SELECT DISTINCT index_name` of that chunk, then the interval
--         that contains t and the first one after t);
--   `c6`: the source in every source name, the same way, compared with the hash of the item.
-- "Before" is the last event <= t. "After" is the first event > t: it matters only when its window
-- holds t (or it is a resync baseline) AND it changes the verdict, then the verdict is `ambiguous`
-- (`within_poll_window` / `resync_gap`): the change may have happened before or after t.
-- C6 hash compared: `ctxflow.source_hash` of the span, else the `source_hash` of the C1 of the
-- index interval that holds t; against `source_event.source_hash` (N2). Never etag or version.
-- Deletion always wins: a source deleted at t is `stale` over an equal hash and over another
-- source that shows it alive. The view returns codes; the text of each code is in shared/lineage.ts.
CREATE VIEW "context_item_lineage" WITH (security_invoker = on) AS
SELECT
  i.tenant_id, i.project_id, i.environment_id, i.turn_id, i.tool_call_id, i.context_item_id,
  i.rank, i.kind, i.item_ref, i.t, i.t_origin,
  c4.validity, c4.validity_reason_code,
  c6.source_state, c6.source_reason_code,
  c6.published_hash, c6.published_version, c6.published_level, c6.source_name,
  i.span_hash AS item_hash_span,
  c4.index_hash AS item_hash_index,
  CASE WHEN i.span_hash IS NOT NULL THEN 'span' WHEN c4.index_hash IS NOT NULL THEN 'index-c1' END
    AS hash_origin,
  CASE WHEN c6.source_state = 'unknown' THEN 'unresolved'
       WHEN i.span_hash IS NOT NULL AND i.span_hash = c4.index_hash THEN 'verified'
       ELSE 'observed' END AS confidence,
  c4.index_names,
  c4.index_event_ids,
  c6.source_event_ids,
  ARRAY(SELECT DISTINCT ev FROM index_event ie, unnest(ie.evidence_ids) ev
        WHERE ie.id = ANY (c4.index_event_ids) ORDER BY ev) AS index_evidence_ids,
  ARRAY(SELECT DISTINCT ev FROM source_event se, unnest(se.evidence_ids) ev
        WHERE se.id = ANY (c6.source_event_ids) ORDER BY ev) AS source_evidence_ids
FROM (
  SELECT ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, tc.id AS tool_call_id,
         ci.id AS context_item_id, ci.rank, ci.kind, ci.item_ref,
         coalesce(tc.started_at, tu.started_at) AS t,
         CASE WHEN tc.started_at IS NOT NULL THEN 'tool_call'
              WHEN tu.started_at IS NOT NULL THEN 'turn' END AS t_origin,
         nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         EXISTS (SELECT 1 FROM environment_signal es
                 WHERE es.tenant_id = ci.tenant_id AND es.project_id = ci.project_id
                   AND es.environment_id = ci.environment_id AND es.signal = 'S9') AS has_s9,
         EXISTS (SELECT 1 FROM environment_signal es
                 WHERE es.tenant_id = ci.tenant_id AND es.project_id = ci.project_id
                   AND es.environment_id = ci.environment_id AND es.signal = 'S10') AS has_s10
  FROM context_item ci
  JOIN tool_call tc ON tc.id = ci.tool_call_id
  JOIN turn tu ON tu.id = tc.turn_id
) i
CROSS JOIN LATERAL (
  SELECT
    CASE
      WHEN i.kind <> 'chunk' THEN 'unknown'
      WHEN i.t IS NULL THEN 'unknown'
      WHEN NOT i.has_s9 THEN 'unknown'
      WHEN count(*) = 0 THEN 'unknown'
      WHEN count(DISTINCT p.validity) FILTER (WHERE p.validity IN ('valid', 'not_valid')) > 1
        THEN 'ambiguous'
      WHEN bool_or(p.validity = 'ambiguous') THEN 'ambiguous'
      WHEN bool_or(p.validity = 'valid') THEN 'valid'
      WHEN bool_or(p.validity = 'not_valid') THEN 'not_valid'
      ELSE 'unknown'
    END AS validity,
    CASE
      WHEN i.kind <> 'chunk' THEN 'not_a_chunk'
      WHEN i.t IS NULL THEN 'no_retrieval_time'
      WHEN NOT i.has_s9 THEN 'no_index_signal'
      WHEN count(*) = 0 THEN 'never_observed'
      WHEN count(DISTINCT p.validity) FILTER (WHERE p.validity IN ('valid', 'not_valid')) > 1
        THEN 'multiple_indexes'
      WHEN bool_or(p.validity = 'ambiguous')
        THEN min(p.reason) FILTER (WHERE p.validity = 'ambiguous')
      WHEN bool_or(p.validity = 'valid') THEN 'in_interval'
      WHEN bool_or(p.validity = 'not_valid')
        THEN min(p.reason) FILTER (WHERE p.validity = 'not_valid')
      ELSE 'never_observed'
    END AS validity_reason_code,
    (array_agg(p.cur_hash ORDER BY p.cur_from DESC)
       FILTER (WHERE p.validity = 'valid' AND p.cur_hash IS NOT NULL))[1] AS index_hash,
    coalesce(array_agg(DISTINCT p.index_name) FILTER (WHERE p.index_name IS NOT NULL),
             '{}'::text[]) AS index_names,
    coalesce(array_agg(DISTINCT x.eid) FILTER (WHERE x.eid IS NOT NULL), '{}'::bigint[])
      AS index_event_ids
  FROM (
    SELECT n.index_name, cur.event_id AS cur_event, nxt.event_id AS nxt_event,
           cur.source_hash AS cur_hash, cur.valid_from AS cur_from,
           CASE
             WHEN cur.event_id IS NULL THEN
               CASE WHEN nxt.resync OR nxt.op <> 'insert' THEN 'unknown'
                    WHEN i.t >= nxt.window_start THEN 'ambiguous'
                    ELSE 'not_valid' END
             WHEN nxt.event_id IS NOT NULL
                  AND (nxt.resync OR i.t >= nxt.window_start)
                  AND cur.deleted <> nxt.deleted THEN 'ambiguous'
             WHEN cur.deleted THEN 'not_valid'
             ELSE 'valid'
           END AS validity,
           CASE
             WHEN cur.event_id IS NULL THEN
               CASE WHEN nxt.resync OR nxt.op <> 'insert' THEN 'never_observed'
                    WHEN i.t >= nxt.window_start THEN 'within_poll_window'
                    ELSE 'not_indexed_yet' END
             WHEN nxt.event_id IS NOT NULL
                  AND (nxt.resync OR i.t >= nxt.window_start)
                  AND cur.deleted <> nxt.deleted
               THEN CASE WHEN nxt.resync THEN 'resync_gap' ELSE 'within_poll_window' END
             WHEN cur.deleted THEN 'deleted_before_t'
             ELSE 'in_interval'
           END AS reason
    FROM (SELECT DISTINCT e.index_name FROM index_event e
          WHERE i.kind = 'chunk' AND i.t IS NOT NULL AND i.has_s9
            AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
            AND e.environment_id = i.environment_id AND e.chunk_id = i.item_ref) n
    LEFT JOIN LATERAL (
      SELECT c.* FROM chunk_interval c
      WHERE c.tenant_id = i.tenant_id AND c.project_id = i.project_id
        AND c.environment_id = i.environment_id AND c.chunk_id = i.item_ref
        AND c.index_name = n.index_name AND c.valid_from <= i.t
      ORDER BY c.valid_from DESC, c.event_id DESC LIMIT 1) cur ON true
    LEFT JOIN LATERAL (
      SELECT c.* FROM chunk_interval c
      WHERE c.tenant_id = i.tenant_id AND c.project_id = i.project_id
        AND c.environment_id = i.environment_id AND c.chunk_id = i.item_ref
        AND c.index_name = n.index_name AND c.valid_from > i.t
      ORDER BY c.valid_from, c.event_id LIMIT 1) nxt ON true
  ) p
  LEFT JOIN LATERAL (VALUES (p.cur_event), (CASE WHEN p.validity = 'ambiguous' THEN p.nxt_event END))
    x (eid) ON true
) c4
CROSS JOIN LATERAL (
  SELECT
    CASE
      WHEN i.source_id IS NULL THEN 'unknown'
      WHEN i.t IS NULL THEN 'unknown'
      WHEN NOT i.has_s10 THEN 'unknown'
      WHEN count(*) = 0 THEN 'unknown'
      WHEN bool_or(r.amb IS NULL AND r.code = 'source_deleted') THEN 'stale'
      WHEN bool_or(r.amb IS NOT NULL) THEN 'ambiguous'
      WHEN count(DISTINCT r.pub_hash) FILTER (WHERE r.code IN ('hash_match', 'hash_mismatch')) > 1
        THEN 'ambiguous'
      WHEN bool_or(r.code = 'hash_mismatch') THEN 'stale'
      WHEN bool_or(r.code = 'hash_match') THEN 'current'
      ELSE 'unknown'
    END AS source_state,
    CASE
      WHEN i.source_id IS NULL THEN 'no_source_id'
      WHEN i.t IS NULL THEN 'no_retrieval_time'
      WHEN NOT i.has_s10 THEN 'no_source_signal'
      WHEN count(*) = 0 THEN 'source_not_observed'
      WHEN bool_or(r.amb IS NULL AND r.code = 'source_deleted') THEN 'source_deleted'
      WHEN bool_or(r.amb IS NOT NULL) THEN min(r.amb)
      WHEN count(DISTINCT r.pub_hash) FILTER (WHERE r.code IN ('hash_match', 'hash_mismatch')) > 1
        THEN 'multiple_sources'
      WHEN bool_or(r.code = 'hash_mismatch') THEN 'hash_mismatch'
      WHEN bool_or(r.code = 'hash_match') THEN 'hash_match'
      WHEN bool_or(r.code = 'no_item_hash') THEN 'no_item_hash'
      WHEN bool_or(r.code = 'source_level_n1') THEN 'source_level_n1'
      ELSE 'source_not_observed'
    END AS source_reason_code,
    (array_agg(r.pub_hash ORDER BY r.rank, r.source_name))[1] AS published_hash,
    (array_agg(r.pub_version ORDER BY r.rank, r.source_name))[1] AS published_version,
    (array_agg(r.pub_level ORDER BY r.rank, r.source_name))[1] AS published_level,
    (array_agg(r.source_name ORDER BY r.rank, r.source_name))[1] AS source_name,
    coalesce(array_agg(DISTINCT x.eid) FILTER (WHERE x.eid IS NOT NULL), '{}'::bigint[])
      AS source_event_ids
  FROM (
    SELECT q.*,
           CASE q.code WHEN 'source_deleted' THEN 0 WHEN 'hash_mismatch' THEN 1
                WHEN 'hash_match' THEN 2 WHEN 'no_item_hash' THEN 3
                WHEN 'source_level_n1' THEN 4 ELSE 5 END AS rank
    FROM (
      SELECT n.source_name, cur.event_id AS cur_event,
             CASE WHEN w.nxt_ambiguous THEN nxt.event_id END AS nxt_event,
             cur.source_hash AS pub_hash, cur.version AS pub_version, cur.level AS pub_level,
             k.cur_code AS code,
             CASE WHEN w.nxt_ambiguous
                  THEN CASE WHEN nxt.resync THEN 'resync_gap' ELSE 'within_poll_window' END
             END AS amb
      FROM (SELECT DISTINCT e.source_name FROM source_event e
            WHERE i.source_id IS NOT NULL AND i.t IS NOT NULL AND i.has_s10
              AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id AND e.source_id = i.source_id) n
      LEFT JOIN LATERAL (
        SELECT s.* FROM source_publication s
        WHERE s.tenant_id = i.tenant_id AND s.project_id = i.project_id
          AND s.environment_id = i.environment_id AND s.source_id = i.source_id
          AND s.source_name = n.source_name AND s.valid_from <= i.t
        ORDER BY s.valid_from DESC, s.event_id DESC LIMIT 1) cur ON true
      LEFT JOIN LATERAL (
        SELECT s.* FROM source_publication s
        WHERE s.tenant_id = i.tenant_id AND s.project_id = i.project_id
          AND s.environment_id = i.environment_id AND s.source_id = i.source_id
          AND s.source_name = n.source_name AND s.valid_from > i.t
        ORDER BY s.valid_from, s.event_id LIMIT 1) nxt ON true
      CROSS JOIN LATERAL (SELECT coalesce(i.span_hash, c4.index_hash) AS item_hash) h
      CROSS JOIN LATERAL (
        SELECT
          CASE WHEN cur.event_id IS NULL THEN 'source_not_observed'
               WHEN cur.deleted THEN 'source_deleted'
               WHEN cur.level = 'N1' OR cur.source_hash IS NULL THEN 'source_level_n1'
               WHEN h.item_hash IS NULL THEN 'no_item_hash'
               WHEN cur.source_hash = h.item_hash THEN 'hash_match'
               ELSE 'hash_mismatch' END AS cur_code,
          CASE WHEN nxt.event_id IS NULL THEN NULL
               WHEN nxt.deleted THEN 'source_deleted'
               WHEN nxt.level = 'N1' OR nxt.source_hash IS NULL THEN 'source_level_n1'
               WHEN h.item_hash IS NULL THEN 'no_item_hash'
               WHEN nxt.source_hash = h.item_hash THEN 'hash_match'
               ELSE 'hash_mismatch' END AS nxt_code
      ) k
      CROSS JOIN LATERAL (
        -- The first event after t changes the state seen at t, and t may be before the change.
        SELECT (cur.event_id IS NOT NULL AND nxt.event_id IS NOT NULL
                AND (nxt.resync OR i.t >= nxt.window_start)
                AND (CASE k.cur_code WHEN 'source_deleted' THEN 's' WHEN 'hash_mismatch' THEN 's'
                          WHEN 'hash_match' THEN 'c' ELSE 'u' END)
                    <> (CASE k.nxt_code WHEN 'source_deleted' THEN 's' WHEN 'hash_mismatch' THEN 's'
                             WHEN 'hash_match' THEN 'c' ELSE 'u' END)) AS nxt_ambiguous
      ) w
    ) q
  ) r
  LEFT JOIN LATERAL (VALUES (r.cur_event), (r.nxt_event)) x (eid) ON true
) c6;
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "chunk_interval", "source_publication", "context_item_lineage"
  FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "chunk_interval", "source_publication", "context_item_lineage" TO ctxflow_app;
--> statement-breakpoint
-- Guard: the views run with the privileges of their caller (RLS applies) and are read only.
DO $$
DECLARE
  v text;
BEGIN
  FOREACH v IN ARRAY ARRAY['chunk_interval', 'source_publication', 'context_item_lineage'] LOOP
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
END $$;
