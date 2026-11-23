-- Stale context (M12 T4): omission `stale_context`, metric C6 and the aggregate path.
--
-- 1. `lineage_verdict(...)`: the C4 / C6 rules of 0030, moved VERBATIM out of the view
--    `context_item_lineage` into a function of one item (its key and the time t). The view, the
--    omission branch and the aggregate `c6_slice` all call it: the rules live in one place. A
--    single-SELECT SQL table function, so the planner inlines it into the caller (same plan as
--    the view of 0030). `SECURITY INVOKER` (the default): RLS applies to the caller.
-- 2. `context_item_lineage` is rebuilt on top of it (same columns).
-- 3. `c6_slice(...)`: C6 of the items of a slice (environment, dates, agent), one row per
--    (turn, item_ref), evaluated ONCE per distinct (item key, class of t). The verdict depends
--    on t only through comparisons with the times of the events of the chunk and of the source
--    (`observed_at`, the start of the window, the first event of each index), so two retrievals
--    of the same item with the same set of those times at or before t get the same verdict:
--    the verdict is computed at the latest such time (`t_canon`, or -infinity) and shared. Exact,
--    not an approximation. The environment signals S9 / S10 are read once. It returns the state,
--    the reason and the level only (the metric and the counts need no evidence), so the
--    evidence of `lineage_verdict` is never computed on this path.
-- 4. `omission` is recreated with the branch `stale_context`: one row per (turn, item_ref) whose
--    C6 is `stale`. Twin items (client and server side of one retrieval) count once: the item
--    that declares the most (source id, then source hash), else the lowest id: the function
--    `c6_turn_items`, used by `c6_slice`, this branch and the availability checks of the readers.
CREATE FUNCTION "lineage_verdict"(
  p_tenant text, p_project text, p_environment text, p_kind text, p_item_ref text,
  p_source_id text, p_source_key text, p_span_hash text, p_span_version text,
  p_t timestamptz, p_has_s9 boolean, p_has_s10 boolean)
RETURNS TABLE (
  validity text, validity_reason_code text, source_state text, source_reason_code text,
  published_hash text, published_version text, published_level text, source_name text,
  hash_origin text, confidence text, index_names text[], index_event_ids bigint[],
  source_event_ids bigint[], index_evidence_ids bigint[], source_evidence_ids bigint[])
LANGUAGE sql STABLE AS $lineage$
SELECT
  c4.validity, c4.validity_reason_code,
  c6.source_state, c6.source_reason_code,
  c6.published_hash, c6.published_version, c6.published_level, c6.source_name,
  CASE WHEN i.span_hash IS NOT NULL THEN 'span'
       WHEN c4.cand_has_hash THEN 'index-c1' END
    AS hash_origin,
  CASE WHEN c6.source_state = 'unknown' THEN 'unresolved'
       WHEN c4.c1_verified THEN 'verified'
       ELSE 'observed' END AS confidence,
  c4.index_names,
  ARRAY(SELECT DISTINCT e FROM unnest(c6.index_event_ids) e ORDER BY e) AS index_event_ids,
  c6.source_event_ids,
  ARRAY(SELECT DISTINCT ev FROM index_event ie, unnest(ie.evidence_ids) ev
        WHERE ie.id = ANY (c6.index_event_ids) ORDER BY ev) AS index_evidence_ids,
  ARRAY(SELECT DISTINCT ev FROM source_event se, unnest(se.evidence_ids) ev
        WHERE se.id = ANY (c6.source_event_ids) ORDER BY ev) AS source_evidence_ids
FROM (SELECT p_tenant AS tenant_id, p_project AS project_id, p_environment AS environment_id,
             p_kind AS kind, p_item_ref AS item_ref, p_source_id AS source_id,
             p_source_key AS source_key, p_span_hash AS span_hash,
             p_span_version AS span_version, p_t AS t, p_has_s9 AS has_s9,
             p_has_s10 AS has_s10) i
CROSS JOIN LATERAL (
  SELECT
    CASE
      WHEN i.kind <> 'chunk' THEN 'unknown'
      WHEN i.t IS NULL THEN 'unknown'
      WHEN NOT i.has_s9 THEN 'unknown'
      WHEN count(DISTINCT p.index_name) = 0 THEN 'unknown'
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
      WHEN count(DISTINCT p.index_name) = 0 THEN 'never_observed'
      WHEN count(DISTINCT p.validity) FILTER (WHERE p.validity IN ('valid', 'not_valid')) > 1
        THEN 'multiple_indexes'
      WHEN bool_or(p.validity = 'ambiguous')
        THEN min(p.reason) FILTER (WHERE p.validity = 'ambiguous')
      WHEN bool_or(p.validity = 'valid') THEN 'in_interval'
      WHEN bool_or(p.validity = 'not_valid')
        THEN min(p.reason) FILTER (WHERE p.validity = 'not_valid')
      ELSE 'never_observed'
    END AS validity_reason_code,
    -- Index-hash fallback of C6 (used only when the span has no `source_hash`), one rule:
    --   per index, candidates = {hash of the interval that holds t (`cur`; NULL = UNKNOWN when
    --   the interval has none)} + {hash of the next event (`nxt`), only when `cur` exists and t
    --   is inside the window of `nxt` or `nxt` is a resync baseline}; no `cur`, no candidates.
    --   A candidate whose interval declares another `source_id` than the span is dropped.
    --   C6 judges each candidate (UNKNOWN judges as unknown); equal verdicts give that verdict,
    --   else `ambiguous` (`multiple_indexes`, `resync_gap` or `within_poll_window`), and every
    --   candidate event goes to the evidence.
    coalesce(jsonb_agg(jsonb_build_object('h', p.cur_hash, 'grp', 'cur', 'resync', false,
                                          'idx', p.index_name, 'ev', p.cur_event))
               FILTER (WHERE p.cur_cand_ok), '[]'::jsonb)
    || coalesce(jsonb_agg(jsonb_build_object('h', p.nxt_hash, 'grp', 'nxt',
                                             'resync', p.nxt_resync,
                                             'idx', p.index_name, 'ev', p.nxt_event))
               FILTER (WHERE p.nxt_cand_ok), '[]'::jsonb) AS cands,
    coalesce(bool_or(p.cur_hash IS NOT NULL) FILTER (WHERE p.cur_cand_ok), false)
      OR coalesce(bool_or(p.nxt_hash IS NOT NULL) FILTER (WHERE p.nxt_cand_ok), false)
      AS cand_has_hash,
    -- `verified`: the C1 the span declared (source id, version if any, hash) agrees with an
    -- index interval that holds t and no such interval contradicts it.
    (coalesce(bool_or(p.c1_agree), false) AND NOT coalesce(bool_or(p.c1_conflict), false))
      AS c1_verified,
    coalesce(array_agg(DISTINCT p.index_name) FILTER (WHERE p.index_name IS NOT NULL),
             '{}'::text[]) AS index_names,
    coalesce(array_agg(DISTINCT x.eid) FILTER (WHERE x.eid IS NOT NULL), '{}'::bigint[])
      AS index_event_ids
  FROM (
    SELECT n.index_name, cur.event_id AS cur_event, nxt.event_id AS nxt_event,
           cur.source_hash AS cur_hash, nxt.source_hash AS nxt_hash, nxt.resync AS nxt_resync,
           (cur.event_id IS NOT NULL AND NOT cur.deleted
            AND (i.source_id IS NULL OR cur.source_id IS NULL OR cur.source_id = i.source_id))
             AS cur_cand_ok,
           (w.nxt_play AND cur.event_id IS NOT NULL AND NOT nxt.deleted
            AND (i.source_id IS NULL OR nxt.source_id IS NULL OR nxt.source_id = i.source_id))
             AS nxt_cand_ok,
           (cur.event_id IS NOT NULL AND NOT cur.deleted AND i.span_hash IS NOT NULL
            AND cur.source_hash = i.span_hash
            AND (i.source_id IS NULL OR cur.source_id = i.source_id)
            AND (i.span_version IS NULL OR cur.source_version = i.span_version)) AS c1_agree,
           (cur.event_id IS NOT NULL AND NOT cur.deleted
            AND ((i.span_hash IS NOT NULL AND cur.source_hash IS NOT NULL
                  AND cur.source_hash <> i.span_hash)
              OR (i.source_id IS NOT NULL AND cur.source_id IS NOT NULL
                  AND cur.source_id <> i.source_id)
              OR (i.span_version IS NOT NULL AND cur.source_version IS NOT NULL
                  AND cur.source_version <> i.span_version))) AS c1_conflict,
           q.validity, q.reason,
           -- The deciding events: before and after t when they decide; the future insert that
           -- proves the chunk was not there yet.
           CASE WHEN q.validity = 'ambiguous' OR q.reason = 'not_indexed_yet'
                THEN nxt.event_id END AS nxt_decides_event
    FROM (SELECT DISTINCT e.index_name FROM index_event e
          WHERE i.kind = 'chunk' AND i.t IS NOT NULL AND i.has_s9
            AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
            AND e.environment_id = i.environment_id AND e.chunk_id = i.item_ref) n
    LEFT JOIN LATERAL (
      SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash, e.op,
             e.source_id, e.source_version,
             coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                      e.observed_at) AS window_start
      FROM index_event e
      WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
        AND e.environment_id = i.environment_id AND e.chunk_id = i.item_ref
        AND e.index_name = n.index_name AND e.observed_at <= i.t
      ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
    LEFT JOIN LATERAL (
      SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash, e.op,
             e.source_id,
             coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                      e.observed_at) AS window_start
      FROM index_event e
      WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
        AND e.environment_id = i.environment_id AND e.chunk_id = i.item_ref
        AND e.index_name = n.index_name AND e.observed_at > i.t
      ORDER BY e.observed_at, e.id LIMIT 1) nxt ON true
    -- Since when the observer watches this index (its first event of the environment).
    CROSS JOIN LATERAL (
      SELECT min(f.observed_at) AS first_obs FROM index_event f
      WHERE f.tenant_id = i.tenant_id AND f.project_id = i.project_id
        AND f.environment_id = i.environment_id AND f.index_name = n.index_name) fo
    CROSS JOIN LATERAL (
      -- The next event is in play: t is inside its window, or it is a baseline that closes a gap.
      SELECT (nxt.event_id IS NOT NULL
              AND ((cur.event_id IS NOT NULL AND (nxt.resync OR i.t >= nxt.window_start))
                   OR (cur.event_id IS NULL AND NOT nxt.resync AND i.t >= nxt.window_start)))
             AS nxt_play
    ) w
    CROSS JOIN LATERAL (
      SELECT
        CASE
          WHEN cur.event_id IS NULL THEN
            CASE WHEN i.t < fo.first_obs OR nxt.resync OR nxt.op <> 'insert' THEN 'unknown'
                 WHEN w.nxt_play THEN 'ambiguous'
                 ELSE 'not_valid' END
          WHEN w.nxt_play AND cur.deleted <> nxt.deleted THEN 'ambiguous'
          WHEN cur.deleted THEN 'not_valid'
          ELSE 'valid'
        END AS validity,
        CASE
          WHEN cur.event_id IS NULL THEN
            CASE WHEN i.t < fo.first_obs OR nxt.resync OR nxt.op <> 'insert' THEN 'never_observed'
                 WHEN w.nxt_play THEN 'within_poll_window'
                 ELSE 'not_indexed_yet' END
          WHEN w.nxt_play AND cur.deleted <> nxt.deleted
            THEN CASE WHEN nxt.resync THEN 'resync_gap' ELSE 'within_poll_window' END
          WHEN cur.deleted THEN 'deleted_before_t'
          ELSE 'in_interval'
        END AS reason
    ) q
  ) p
  LEFT JOIN LATERAL (VALUES (p.cur_event), (p.nxt_decides_event)) x (eid) ON true
) c4
CROSS JOIN LATERAL (
  SELECT
    CASE WHEN count(DISTINCT s.source_state) > 1 THEN 'ambiguous' ELSE min(s.source_state) END
      AS source_state,
    CASE
      WHEN count(DISTINCT s.source_state) > 1 THEN
        coalesce(min(s.source_reason_code) FILTER (WHERE s.source_state = 'ambiguous'),
                 CASE WHEN count(DISTINCT s.source_state) FILTER (WHERE s.grp = 'cur') > 1
                      THEN 'multiple_indexes'
                      WHEN coalesce(bool_or(s.resync) FILTER (WHERE s.grp = 'nxt'), false)
                      THEN 'resync_gap'
                      ELSE 'within_poll_window' END)
      ELSE (array_agg(s.source_reason_code ORDER BY s.ord))[1]
    END AS source_reason_code,
    (array_agg(s.published_hash ORDER BY s.ord))[1] AS published_hash,
    (array_agg(s.published_version ORDER BY s.ord))[1] AS published_version,
    (array_agg(s.published_level ORDER BY s.ord))[1] AS published_level,
    (array_agg(s.source_name ORDER BY s.ord))[1] AS source_name,
    -- Index events: the ones C4 used, plus every candidate event when the candidates disagree.
    (c4.index_event_ids
       || CASE WHEN count(DISTINCT s.source_state) > 1
               THEN coalesce(array_agg(DISTINCT s.ev) FILTER (WHERE s.ev IS NOT NULL),
                             '{}'::bigint[])
               ELSE '{}'::bigint[] END) AS index_event_ids,
    coalesce(array_agg(DISTINCT y.eid) FILTER (WHERE y.eid IS NOT NULL), '{}'::bigint[])
      AS source_event_ids
  FROM (
    -- One verdict per candidate hash of the item.
    SELECT v.h, v.grp, v.ord, v.resync, v.ev, b.*
    FROM (
      SELECT i.span_hash AS h, 'span' AS grp, 0 AS ord, false AS resync, NULL::bigint AS ev
        WHERE i.span_hash IS NOT NULL
      UNION ALL
      SELECT x.h, x.grp, CASE x.grp WHEN 'cur' THEN 1 ELSE 2 END, x.resync, x.ev
        FROM jsonb_to_recordset(c4.cands)
             AS x (h text, grp text, resync boolean, idx text, ev bigint)
        WHERE i.span_hash IS NULL
      UNION ALL
      SELECT NULL, 'none', 3, false, NULL::bigint
        WHERE i.span_hash IS NULL AND jsonb_array_length(c4.cands) = 0
    ) v
    CROSS JOIN LATERAL (
      -- Sources, one rule (the same as for the index hash): the COMBINED C6 outcome (deletion
      -- precedence, then several sources) is computed for the base case, with every source as at
      -- `cur` (its last event <= t), and for each alternative in which ONE source whose next
      -- event (`nxt`) is in play (t inside its window, or a resync baseline) is already at
      -- `nxt`. If any alternative changes the combined state, the item is `ambiguous`, with the
      -- reason of that alternative (`resync_gap` for a resync `nxt`, else `within_poll_window`)
      -- and its event in the evidence. A source with no `nxt` in play never gives ambiguity.
      SELECT
        CASE WHEN bool_or(w.source_state <> w.base_state) THEN 'ambiguous'
             ELSE min(w.base_state) END AS source_state,
        CASE
          WHEN NOT bool_or(w.source_state <> w.base_state) OR min(w.base_state) = 'ambiguous'
            THEN (array_agg(w.source_reason_code) FILTER (WHERE w.flip IS NULL))[1]
          ELSE (array_agg(CASE WHEN w.flip_resync THEN 'resync_gap' ELSE 'within_poll_window' END
                          ORDER BY w.flip) FILTER (WHERE w.source_state <> w.base_state))[1]
        END AS source_reason_code,
        (array_agg(w.published_hash) FILTER (WHERE w.flip IS NULL))[1] AS published_hash,
        (array_agg(w.published_version) FILTER (WHERE w.flip IS NULL))[1] AS published_version,
        (array_agg(w.published_level) FILTER (WHERE w.flip IS NULL))[1] AS published_level,
        (array_agg(w.source_name) FILTER (WHERE w.flip IS NULL))[1] AS source_name,
        coalesce(array_agg(DISTINCT z.eid) FILTER (WHERE z.eid IS NOT NULL), '{}'::bigint[])
          AS source_event_ids
      FROM (
        SELECT o.*, first_value(o.source_state) OVER (ORDER BY (o.flip IS NOT NULL), o.flip)
                      AS base_state
        FROM (SELECT jsonb_agg(to_jsonb(q)) AS rows FROM (
          SELECT n.source_name, cur.event_id AS cur_event, nxt.event_id AS nxt_event,
                 k.cur_code, k.nxt_code,
                 (cur.event_id IS NOT NULL AND nxt.event_id IS NOT NULL
                  AND (nxt.resync OR i.t >= nxt.window_start)) AS nxt_play,
                 coalesce(nxt.resync, false) AS nxt_resync,
                 cur.source_hash AS pub_hash, cur.version AS pub_version, cur.level AS pub_level,
                 nxt.source_hash AS nxt_pub_hash, nxt.version AS nxt_pub_version,
                 nxt.level AS nxt_pub_level
          FROM (SELECT DISTINCT e.source_name FROM source_event e
                WHERE i.source_id IS NOT NULL AND i.t IS NOT NULL AND i.has_s10
                  AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
                  AND e.environment_id = i.environment_id AND e.source_id = i.source_key) n
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id AND e.source_id = i.source_key
              AND e.source_name = n.source_name AND e.observed_at <= i.t
            ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level,
                   coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                            e.observed_at) AS window_start
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id AND e.source_id = i.source_key
              AND e.source_name = n.source_name AND e.observed_at > i.t
            ORDER BY e.observed_at, e.id LIMIT 1) nxt ON true
          CROSS JOIN LATERAL (
            SELECT
              CASE WHEN cur.event_id IS NULL THEN 'source_not_observed'
                   WHEN cur.deleted THEN 'source_deleted'
                   WHEN cur.level = 'N1' THEN 'source_level_n1'
                   WHEN cur.source_hash IS NULL THEN 'no_published_hash'
                   WHEN v.h IS NULL THEN 'no_item_hash'
                   WHEN cur.source_hash = v.h THEN 'hash_match'
                   ELSE 'hash_mismatch' END AS cur_code,
              CASE WHEN nxt.event_id IS NULL THEN NULL
                   WHEN nxt.deleted THEN 'source_deleted'
                   WHEN nxt.level = 'N1' THEN 'source_level_n1'
                   WHEN nxt.source_hash IS NULL THEN 'no_published_hash'
                   WHEN v.h IS NULL THEN 'no_item_hash'
                   WHEN nxt.source_hash = v.h THEN 'hash_match'
                   ELSE 'hash_mismatch' END AS nxt_code
          ) k
        ) q) rr
        CROSS JOIN LATERAL (
          SELECT NULL::text AS flip
          UNION ALL
          SELECT x ->> 'source_name'
          FROM jsonb_array_elements(coalesce(rr.rows, '[]'::jsonb)) x
          WHERE (x ->> 'nxt_play')::boolean
        ) sc
        CROSS JOIN LATERAL (
          -- Combined outcome of the scenario `sc.flip` (NULL: the base case).
          SELECT
            sc.flip AS flip,
            CASE
              WHEN i.source_id IS NULL THEN 'unknown'
              WHEN i.t IS NULL THEN 'unknown'
              WHEN NOT i.has_s10 THEN 'unknown'
              WHEN count(*) = 0 THEN 'unknown'
              WHEN bool_or(c.code = 'source_deleted') THEN 'stale'
              WHEN count(DISTINCT c.hash)
                   FILTER (WHERE c.code IN ('hash_match', 'hash_mismatch')) > 1 THEN 'ambiguous'
              WHEN bool_or(c.code = 'hash_mismatch') THEN 'stale'
              WHEN bool_or(c.code = 'hash_match') THEN 'current'
              ELSE 'unknown'
            END AS source_state,
            CASE
              WHEN i.source_id IS NULL THEN 'no_source_id'
              WHEN i.t IS NULL THEN 'no_retrieval_time'
              WHEN NOT i.has_s10 THEN 'no_source_signal'
              WHEN count(*) = 0 THEN 'source_not_observed'
              WHEN bool_or(c.code = 'source_deleted') THEN 'source_deleted'
              WHEN count(DISTINCT c.hash)
                   FILTER (WHERE c.code IN ('hash_match', 'hash_mismatch')) > 1
                THEN 'multiple_sources'
              WHEN bool_or(c.code = 'hash_mismatch') THEN 'hash_mismatch'
              WHEN bool_or(c.code = 'hash_match') THEN 'hash_match'
              WHEN bool_or(c.code = 'no_item_hash') THEN 'no_item_hash'
              WHEN bool_or(c.code = 'no_published_hash') THEN 'no_published_hash'
              WHEN bool_or(c.code = 'source_level_n1') THEN 'source_level_n1'
              ELSE 'source_not_observed'
            END AS source_reason_code,
            (array_agg(c.hash ORDER BY c.rank, r.source_name))[1] AS published_hash,
            (array_agg(c.pub_version ORDER BY c.rank, r.source_name))[1] AS published_version,
            (array_agg(c.pub_level ORDER BY c.rank, r.source_name))[1] AS published_level,
            (array_agg(r.source_name ORDER BY c.rank, r.source_name))[1] AS source_name,
            coalesce(bool_or(r.nxt_resync) FILTER (WHERE r.source_name = sc.flip), false)
              AS flip_resync,
            CASE WHEN sc.flip IS NULL
                 THEN coalesce(array_agg(r.cur_event) FILTER (WHERE r.cur_event IS NOT NULL),
                               '{}'::bigint[])
                 ELSE coalesce(array_agg(r.nxt_event) FILTER (WHERE r.source_name = sc.flip),
                               '{}'::bigint[]) END AS eids
          FROM jsonb_to_recordset(coalesce(rr.rows, '[]'::jsonb)) AS r (
                 source_name text, cur_event bigint, nxt_event bigint, cur_code text,
                 nxt_code text, nxt_play boolean, nxt_resync boolean, pub_hash text,
                 pub_version text, pub_level text, nxt_pub_hash text, nxt_pub_version text,
                 nxt_pub_level text)
          CROSS JOIN LATERAL (
            SELECT CASE WHEN r.source_name = sc.flip THEN r.nxt_code ELSE r.cur_code END AS code,
                   CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_hash ELSE r.pub_hash END
                     AS hash,
                   CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_version ELSE r.pub_version END
                     AS pub_version,
                   CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_level ELSE r.pub_level END
                     AS pub_level,
                   CASE CASE WHEN r.source_name = sc.flip THEN r.nxt_code ELSE r.cur_code END
                     WHEN 'source_deleted' THEN 0 WHEN 'hash_mismatch' THEN 1
                     WHEN 'hash_match' THEN 2 WHEN 'no_item_hash' THEN 3
                     WHEN 'no_published_hash' THEN 4 WHEN 'source_level_n1' THEN 4
                     ELSE 5 END AS rank
          ) c
        ) o
      ) w
      LEFT JOIN LATERAL unnest(CASE WHEN w.flip IS NULL OR w.source_state <> w.base_state
                                    THEN w.eids ELSE '{}'::bigint[] END) z (eid) ON true
    ) b
  ) s
  LEFT JOIN LATERAL unnest(s.source_event_ids) y (eid) ON true
) c6
$lineage$;
--> statement-breakpoint
DROP VIEW "context_item_lineage";
--> statement-breakpoint
CREATE VIEW "context_item_lineage" WITH (security_invoker = on) AS
SELECT
  i.tenant_id, i.project_id, i.environment_id, i.turn_id, i.tool_call_id, i.context_item_id,
  i.rank, i.kind, i.item_ref, i.t, i.t_origin,
  v.validity, v.validity_reason_code, v.source_state, v.source_reason_code,
  v.published_hash, v.published_version, v.published_level, v.source_name,
  v.hash_origin, v.confidence, v.index_names, v.index_event_ids, v.source_event_ids,
  v.index_evidence_ids, v.source_evidence_ids
FROM (
  SELECT ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, tc.id AS tool_call_id,
         ci.id AS context_item_id, ci.rank, ci.kind, ci.item_ref,
         coalesce(tc.started_at, tu.started_at) AS t,
         CASE WHEN tc.started_at IS NOT NULL THEN 'tool_call'
              WHEN tu.started_at IS NOT NULL THEN 'turn' END AS t_origin,
         nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
         ci.source_key,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
         s.has_s9, s.has_s10
  FROM context_item ci
  JOIN tool_call tc ON tc.id = ci.tool_call_id
  JOIN turn tu ON tu.id = tc.turn_id
  CROSS JOIN LATERAL (
    SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
           coalesce(bool_or(es.signal = 'S10'), false) AS has_s10
    FROM environment_signal es
    WHERE es.tenant_id = ci.tenant_id AND es.project_id = ci.project_id
      AND es.environment_id = ci.environment_id AND es.signal IN ('S9', 'S10')
  ) s
) i
CROSS JOIN LATERAL lineage_verdict(i.tenant_id, i.project_id, i.environment_id, i.kind,
  i.item_ref, i.source_id, i.source_key, i.span_hash, i.span_version, i.t, i.has_s9,
  i.has_s10) v;
--> statement-breakpoint
CREATE FUNCTION "c6_turn_items"(p_turn bigint)
RETURNS TABLE (
  context_item_id bigint, tool_call_id bigint, item_ref text, kind text, source_id text,
  source_key text, span_hash text, span_version text, t timestamptz,
  item_evidence_ids bigint[], call_evidence_ids bigint[])
LANGUAGE sql STABLE AS $items$
-- The items C6 judges in a turn: ONE per item_ref (the twin items of a client and a server call
-- count once): the one that declares the most (source id, then source hash), else the lowest id.
-- The single place of this rule: c6_slice, the omission branch and the availability checks use it.
SELECT DISTINCT ON (y.item_ref) y.*
FROM (
  SELECT ci.id AS context_item_id, ci.tool_call_id, ci.item_ref, ci.kind,
         nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id, ci.source_key,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
         coalesce(tc.started_at, tu.started_at) AS t,
         ci.evidence_ids AS item_evidence_ids, tc.evidence_ids AS call_evidence_ids
  FROM turn tu
  JOIN tool_call tc ON tc.turn_id = tu.id
  JOIN context_item ci ON ci.tool_call_id = tc.id
  WHERE tu.id = p_turn
) y
ORDER BY y.item_ref, (y.source_id IS NULL), (y.span_hash IS NULL), y.context_item_id
$items$;
--> statement-breakpoint
CREATE FUNCTION "c6_slice"(
  p_tenant text, p_project text, p_environment text,
  p_from timestamptz, p_to timestamptz, p_agent bigint)
RETURNS TABLE (
  turn_id bigint, agent_id bigint, occurred_at timestamptz, context_item_id bigint,
  item_ref text, kind text, source_id text, source_key text, t timestamptz, source_state text,
  source_reason_code text, published_level text)
LANGUAGE sql STABLE AS $c6$
WITH sig AS (
  SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
         coalesce(bool_or(es.signal = 'S10'), false) AS has_s10
  FROM environment_signal es
  WHERE es.tenant_id = p_tenant AND es.project_id = p_project
    AND es.environment_id = p_environment AND es.signal IN ('S9', 'S10')
), items AS MATERIALIZED (
  -- One item per (turn, item_ref) of the slice (the rule of `c6_turn_items`); the turn is a filter
  -- on `turn`, as in the metric views.
  SELECT tu.id AS turn_id, tu.agent_id,
         coalesce(tu.started_at, tu.ended_at, tu.created_at) AS occurred_at,
         x.context_item_id, x.item_ref, x.kind, x.source_id, x.source_key, x.span_hash,
         x.span_version, x.t,
         md5(row(x.kind, x.item_ref, x.source_id, x.source_key)::text) AS kid
  FROM turn tu
  CROSS JOIN LATERAL c6_turn_items(tu.id) x
  WHERE tu.tenant_id = p_tenant AND tu.project_id = p_project
    AND tu.environment_id = p_environment
    AND (p_from IS NULL OR coalesce(tu.started_at, tu.ended_at, tu.created_at) >= p_from)
    AND (p_to IS NULL OR coalesce(tu.started_at, tu.ended_at, tu.created_at) < p_to)
    AND (p_agent IS NULL OR tu.agent_id = p_agent)
), bps AS MATERIALIZED (
  -- Times that decide a verdict for the chunk and its source: the events of the chunk (index) and
  -- of the source (`observed_at` and start of the window) and the first event of each index that
  -- holds the chunk. One row per (chunk, source), whatever the hashes of its items.
  SELECT k.kid, array_agg(DISTINCT b.b) AS arr
  FROM (SELECT DISTINCT i.kid, i.kind, i.item_ref, i.source_id, i.source_key FROM items i) k
  CROSS JOIN sig
  CROSS JOIN LATERAL (
    SELECT v.b FROM index_event e
    CROSS JOIN LATERAL (VALUES (e.observed_at),
      (coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                e.observed_at))) v (b)
    WHERE k.kind = 'chunk' AND sig.has_s9 AND e.tenant_id = p_tenant
      AND e.project_id = p_project AND e.environment_id = p_environment
      AND e.chunk_id = k.item_ref
    UNION ALL
    SELECT f.first_obs
    FROM (SELECT DISTINCT e.index_name FROM index_event e
          WHERE k.kind = 'chunk' AND sig.has_s9 AND e.tenant_id = p_tenant
            AND e.project_id = p_project AND e.environment_id = p_environment
            AND e.chunk_id = k.item_ref) n
    CROSS JOIN LATERAL (
      SELECT min(g.observed_at) AS first_obs FROM index_event g
      WHERE g.tenant_id = p_tenant AND g.project_id = p_project
        AND g.environment_id = p_environment AND g.index_name = n.index_name) f
    UNION ALL
    SELECT v.b FROM source_event e
    CROSS JOIN LATERAL (VALUES (e.observed_at),
      (coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                e.observed_at))) v (b)
    WHERE k.source_id IS NOT NULL AND sig.has_s10 AND e.tenant_id = p_tenant
      AND e.project_id = p_project AND e.environment_id = p_environment
      AND e.source_id = k.source_key
  ) b
  GROUP BY k.kid
), classed AS MATERIALIZED (
  SELECT i.*,
         CASE WHEN i.t IS NULL THEN NULL
              ELSE coalesce((SELECT max(x) FROM unnest(b.arr) x WHERE x <= i.t),
                            '-infinity'::timestamptz) END AS t_canon
  FROM items i
  LEFT JOIN bps b ON b.kid = i.kid
), cls AS MATERIALIZED (
  SELECT c.kind, c.item_ref, c.source_id, c.source_key, c.span_hash, c.span_version, c.t_canon,
         array_agg(c.context_item_id) AS ids
  FROM classed c
  GROUP BY c.kind, c.item_ref, c.source_id, c.source_key, c.span_hash, c.span_version, c.t_canon
), verdicts AS MATERIALIZED (
  SELECT u.id, v.source_state, v.source_reason_code, v.published_level
  FROM cls
  CROSS JOIN sig
  CROSS JOIN LATERAL lineage_verdict(p_tenant, p_project, p_environment, cls.kind, cls.item_ref,
    cls.source_id, cls.source_key, cls.span_hash, cls.span_version, cls.t_canon, sig.has_s9,
    sig.has_s10) v
  CROSS JOIN LATERAL unnest(cls.ids) u (id)
)
SELECT c.turn_id, c.agent_id, c.occurred_at, c.context_item_id, c.item_ref, c.kind,
       c.source_id, c.source_key, c.t, v.source_state, v.source_reason_code, v.published_level
FROM classed c
JOIN verdicts v ON v.id = c.context_item_id
$c6$;
--> statement-breakpoint
-- The view of 0025 with the branch `stale_context` at the end (kind documented in README, "Omissions").
DROP VIEW "omission";
--> statement-breakpoint
CREATE VIEW "omission" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, t.id AS turn_id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       'context_ignored'::text AS kind,
       x.item_ref AS subject,
       'no_overlap'::text AS reason_code,
       format('No overlap detected between the item and the answer (score %s, threshold %s)',
              x.score, coalesce(x.threshold::text, 'unknown')) AS reason,
       ARRAY[x.tool_call_id]::bigint[] AS tool_call_ids,
       ARRAY[x.context_item_id]::bigint[] AS context_item_ids,
       ARRAY[x.id]::bigint[] AS usage_assessment_ids,
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids || x.item_evidence_ids) e ORDER BY e)
         AS evidence_ids
FROM turn t
CROSS JOIN LATERAL (
  SELECT a.id, a.item_ref, a.score, a.threshold, a.evidence_ids,
         i.id AS context_item_id, i.tool_call_id, i.evidence_ids AS item_evidence_ids
  FROM usage_assessment a
  JOIN context_item i ON i.id = a.context_item_id
  WHERE a.turn_id = t.id AND a.scoring_method = 'lexical-overlap-v1'
    AND a.score IS NOT NULL AND NOT a.used
    AND NOT EXISTS (SELECT 1 FROM usage_assessment b
                    WHERE b.turn_id = t.id AND b.scoring_method = 'lexical-overlap-v1'
                      AND b.complete IS NOT TRUE)
  OFFSET 0 -- planner fence: keeps the per-turn lookup; do not remove
) x
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'no_retrieval', '', 'no_retrieval_call',
       'The turn has no retrieval call',
       x.call_ids, '{}'::bigint[], '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.evidence_ids) e ORDER BY e)
FROM turn t
CROSS JOIN LATERAL (
  SELECT coalesce(array_agg(c.id ORDER BY c.id), '{}')::bigint[] AS call_ids,
         ARRAY(SELECT DISTINCT e FROM tool_call c2, unnest(c2.evidence_ids) e
               WHERE c2.turn_id = t.id ORDER BY e) AS evidence_ids,
         coalesce(bool_or(c.kind = 'retrieval'), false) AS has_retrieval,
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
       format('Tool call %s ended with status error (%s side)', x.tool_name, x.sides),
       x.call_ids, '{}'::bigint[], '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids) e
             UNION SELECT e FROM tool_call c2, unnest(c2.evidence_ids) e
             WHERE c2.id = ANY (x.call_ids) ORDER BY e)
FROM turn t
CROSS JOIN LATERAL (
  SELECT CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END AS subject,
         (array_agg(c.tool_name ORDER BY (c.side = 'server') DESC, c.id))[1] AS tool_name,
         string_agg(DISTINCT c.side, ' and ' ORDER BY c.side) FILTER (WHERE c.status = 'error') AS sides,
         array_agg(c.id ORDER BY c.id)::bigint[] AS call_ids
  FROM tool_call c
  WHERE c.turn_id = t.id
  GROUP BY CASE WHEN c.pair_id IS NULL THEN 'call:' || c.id::text ELSE 'pair:' || c.pair_id END
  HAVING bool_or(c.status = 'error')
) x
UNION ALL
SELECT t.tenant_id, t.project_id, t.environment_id, t.id, t.conversation_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at),
       'stale_context', x.item_ref, v.source_reason_code,
       format('The source of the item was no longer the published one when it was retrieved (%s)',
              v.source_reason_code),
       ARRAY[x.tool_call_id]::bigint[], ARRAY[x.context_item_id]::bigint[], '{}'::bigint[],
       ARRAY(SELECT DISTINCT e FROM unnest(t.evidence_ids || x.call_evidence_ids
                                           || x.item_evidence_ids || v.index_evidence_ids
                                           || v.source_evidence_ids) e ORDER BY e)
FROM turn t
CROSS JOIN LATERAL c6_turn_items(t.id) x
CROSS JOIN LATERAL (
  SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
         coalesce(bool_or(es.signal = 'S10'), false) AS has_s10
  FROM environment_signal es
  WHERE es.tenant_id = t.tenant_id AND es.project_id = t.project_id
    AND es.environment_id = t.environment_id AND es.signal IN ('S9', 'S10')
) s
CROSS JOIN LATERAL lineage_verdict(t.tenant_id, t.project_id, t.environment_id, x.kind,
  x.item_ref, x.source_id, x.source_key, x.span_hash, x.span_version, x.t,
  s.has_s9, s.has_s10) v
WHERE v.source_state = 'stale';
--> statement-breakpoint
-- Read only: the default privileges of 0002 also grant DML on new relations, views included.
REVOKE ALL ON "omission", "context_item_lineage" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "omission", "context_item_lineage" TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "lineage_verdict"(text, text, text, text, text, text, text, text, text,
  timestamptz, boolean, boolean) FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "c6_slice"(text, text, text, timestamptz, timestamptz, bigint) FROM PUBLIC;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "c6_turn_items"(bigint) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "c6_turn_items"(bigint) TO ctxflow_app;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "lineage_verdict"(text, text, text, text, text, text, text, text, text,
  timestamptz, boolean, boolean) TO ctxflow_app;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "c6_slice"(text, text, text, timestamptz, timestamptz, bigint)
  TO ctxflow_app;
--> statement-breakpoint
-- Guard: views run with the privileges of their caller (RLS applies) and are read only; the
-- functions are SECURITY INVOKER (RLS applies) and only the app role may run them.
DO $$
DECLARE
  v text;
BEGIN
  FOREACH v IN ARRAY ARRAY['omission', 'context_item_lineage'] LOOP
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
  FOREACH v IN ARRAY ARRAY['lineage_verdict', 'c6_slice', 'c6_turn_items'] LOOP
    IF EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
               WHERE n.nspname = 'public' AND p.proname = v AND p.prosecdef) THEN
      RAISE EXCEPTION '%: function must be SECURITY INVOKER', v;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                   WHERE n.nspname = 'public' AND p.proname = v
                     AND has_function_privilege('ctxflow_app', p.oid, 'EXECUTE'))
       OR EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                  WHERE n.nspname = 'public' AND p.proname = v
                    AND has_function_privilege('public', p.oid, 'EXECUTE')) THEN
      RAISE EXCEPTION '%: only the app role may execute the function', v;
    END IF;
  END LOOP;
END $$;
