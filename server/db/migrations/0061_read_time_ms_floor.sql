-- Freshness compares the read instant `t` with the event times at the 1 ms precision floor of OpenTelemetry
-- (6-1, "Frescura sin sondeo"). The OTel JS SDK floors a span START to the ms (`Date.now()`) while its END is
-- start + a sub-ms monotonic delta, so a read that starts right after a write in the same process can carry a
-- start up to 999 us BEFORE the write's end (+1 us = `observed_at`): the read of v2 was judged against v1
-- (`hash_mismatch` / `version_mismatch`). The spec guarantees no ordering inside one ms, so the rule is:
-- same ms -> the write counts as before the read. `t_q = date_trunc('milliseconds', t) + 999 us` is the last
-- instant of the ms of `t` and replaces `t` in every comparison of the read instant with an event time.
-- Storage and adapters do not change. Objects: `chunk_ref_of` (hash lookup of a chunk at the read time), `lineage_verdict` (the deciding lookups, the window tests and
-- the first-observation test), `c6_slice` (the `t_canon` breakpoint search must use the same `t_q`, or items
-- of one ms would share a verdict computed at another instant) and `context_item_resolved` (chunk lookup by
-- hash / id at the read time). Every other line is the one of 0059 / 0053 / 0046.
CREATE OR REPLACE FUNCTION "lineage_verdict"(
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
FROM (SELECT i0.*,
             -- The version the item stands for: the one it declares, else the one of the chunk the
             -- pipeline says was written under its id at t (read from the fenced columns, so the
             -- resolved chunk is not recomputed for every event row).
             coalesce(i0.span_version,
                      (SELECT e.source_version FROM index_event e
                       WHERE e.tenant_id = i0.tenant_id AND e.project_id = i0.project_id
                         AND e.environment_id = i0.environment_id AND e.chunk_id = i0.item_ref
                         AND e.observed_at <= i0.t_q AND e.op <> 'delete'
                         AND (e.origin = 'pipeline' OR NOT i0.pipe)
                       ORDER BY e.observed_at DESC, e.id DESC LIMIT 1)) AS eff_version
      FROM (SELECT p_tenant AS tenant_id, p_project AS project_id, p_environment AS environment_id,
             p_kind AS kind, p_item_ref AS item_ref, p_source_id AS source_id,
             p_source_key AS source_key, p_span_hash AS span_hash,
             p_span_version AS span_version,
             env_has_pipeline(p_tenant, p_project, p_environment) AS pipe,
             p_t AS t,
             -- t at the 1 ms floor of OTel, write-first on ties: the last instant of the ms of t.
             date_trunc('milliseconds', p_t) + interval '999 microseconds' AS t_q,
             p_has_s9 AS has_s9,
             p_has_s10 AS has_s10
      OFFSET 0 /* planner fence: the arguments are computed once, not at every use of them */) i0) i
CROSS JOIN LATERAL (
  SELECT
    CASE
      WHEN i.kind = 'unverifiable' THEN 'unknown'
      WHEN i.kind IN ('content_mismatch', 'hash_ambiguous') THEN 'ambiguous'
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
      WHEN i.kind = 'unverifiable' THEN 'not_verifiable'
      WHEN i.kind IN ('content_mismatch', 'hash_ambiguous') THEN i.kind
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
    FROM (SELECT DISTINCT x.index_name FROM (SELECT e.index_name FROM index_event e
          WHERE i.kind = 'chunk' AND i.t IS NOT NULL AND i.has_s9
            AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
            AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.chunk_id = i.item_ref
          OFFSET 0 /* planner fence: look the chunk up by id; do not walk the index by name */) x) n
    LEFT JOIN LATERAL (
      SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash, e.op,
             e.source_id, e.source_version,
             coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                      e.observed_at) AS window_start
      FROM index_event e
      WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
        AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.chunk_id = i.item_ref
        AND e.index_name = n.index_name AND e.observed_at <= i.t_q
      ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
    LEFT JOIN LATERAL (
      SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash, e.op,
             e.source_id,
             coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                      e.observed_at) AS window_start
      FROM index_event e
      WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
        AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.chunk_id = i.item_ref
        AND e.index_name = n.index_name AND e.observed_at > i.t_q
      ORDER BY e.observed_at, e.id LIMIT 1) nxt ON true
    -- Since when the observer watches this index (its first event of the environment).
    CROSS JOIN LATERAL (
      SELECT min(f.observed_at) AS first_obs FROM index_event f
      WHERE f.tenant_id = i.tenant_id AND f.project_id = i.project_id
        AND f.environment_id = i.environment_id
        AND (f.origin = 'pipeline' OR NOT i.pipe) AND f.index_name = n.index_name) fo
    CROSS JOIN LATERAL (
      -- The next event is in play: t is inside its window, or it is a baseline that closes a gap.
      SELECT (nxt.event_id IS NOT NULL
              AND ((cur.event_id IS NOT NULL AND (nxt.resync OR i.t_q >= nxt.window_start))
                   OR (cur.event_id IS NULL AND NOT nxt.resync AND i.t_q >= nxt.window_start)))
             AS nxt_play
    ) w
    CROSS JOIN LATERAL (
      SELECT
        CASE
          WHEN cur.event_id IS NULL THEN
            CASE WHEN i.t_q < fo.first_obs OR nxt.resync OR nxt.op <> 'insert' THEN 'unknown'
                 WHEN w.nxt_play THEN 'ambiguous'
                 ELSE 'not_valid' END
          WHEN w.nxt_play AND cur.deleted <> nxt.deleted THEN 'ambiguous'
          WHEN cur.deleted THEN 'not_valid'
          ELSE 'valid'
        END AS validity,
        CASE
          WHEN cur.event_id IS NULL THEN
            CASE WHEN i.t_q < fo.first_obs OR nxt.resync OR nxt.op <> 'insert' THEN 'never_observed'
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
          SELECT n.source_name, coalesce(cur.writer, nxt.writer) AS writer, cur.event_id AS cur_event, nxt.event_id AS nxt_event,
                 k.cur_code, k.nxt_code,
                 (cur.event_id IS NOT NULL AND nxt.event_id IS NOT NULL
                  AND (nxt.resync OR i.t_q >= nxt.window_start)) AS nxt_play,
                 coalesce(nxt.resync, false) AS nxt_resync,
                 cur.source_hash AS pub_hash, cur.version AS pub_version, cur.level AS pub_level,
                 nxt.source_hash AS nxt_pub_hash, nxt.version AS nxt_pub_version,
                 nxt.level AS nxt_pub_level
          FROM (SELECT DISTINCT CASE WHEN item_event_kind(i.kind) = 'record' THEN '' ELSE e.source_name END
                        AS source_name
                FROM source_event e
                WHERE i.source_id IS NOT NULL AND i.t IS NOT NULL AND i.has_s10
                  AND i.kind NOT IN ('unverifiable', 'content_mismatch', 'hash_ambiguous')
                  AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
                  AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key
        AND e.kind = item_event_kind(i.kind)) n
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin, e.source_name AS writer
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key
        AND e.kind = item_event_kind(i.kind)
              AND (e.source_name = n.source_name OR item_event_kind(i.kind) = 'record')
              AND e.observed_at <= i.t_q
            ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin, e.source_name AS writer,
                   coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                            e.observed_at) AS window_start
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key
        AND e.kind = item_event_kind(i.kind)
              AND (e.source_name = n.source_name OR item_event_kind(i.kind) = 'record')
              AND e.observed_at > i.t_q
            ORDER BY e.observed_at, e.id LIMIT 1) nxt ON true
          CROSS JOIN LATERAL (
            SELECT
              CASE WHEN cur.event_id IS NULL THEN 'source_not_observed'
                   WHEN cur.deleted THEN 'source_deleted'
                   WHEN cur.origin = 'pipeline' AND (cur.source_hash IS NULL OR v.h IS NULL)
                        AND cur.version IS NOT NULL AND cur.version <> 'unversioned'
                        AND i.eff_version IS NOT NULL AND i.eff_version <> 'unversioned'
                     THEN CASE WHEN cur.version = i.eff_version THEN 'version_match'
                               ELSE 'version_mismatch' END
                   WHEN cur.level = 'N1' AND cur.origin = 'observer' THEN 'source_level_n1'
                   WHEN cur.source_hash IS NULL THEN 'no_published_hash'
                   WHEN v.h IS NULL THEN 'no_item_hash'
                   WHEN cur.source_hash = v.h THEN 'hash_match'
                   ELSE 'hash_mismatch' END AS cur_code,
              CASE WHEN nxt.event_id IS NULL THEN NULL
                   WHEN nxt.deleted THEN 'source_deleted'
                   WHEN nxt.origin = 'pipeline' AND (nxt.source_hash IS NULL OR v.h IS NULL)
                        AND nxt.version IS NOT NULL AND nxt.version <> 'unversioned'
                        AND i.eff_version IS NOT NULL AND i.eff_version <> 'unversioned'
                     THEN CASE WHEN nxt.version = i.eff_version THEN 'version_match'
                               ELSE 'version_mismatch' END
                   WHEN nxt.level = 'N1' AND nxt.origin = 'observer' THEN 'source_level_n1'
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
              WHEN i.kind = 'unverifiable' THEN 'unknown'
              WHEN i.kind IN ('content_mismatch', 'hash_ambiguous') THEN 'ambiguous'
              WHEN i.source_id IS NULL THEN 'unknown'
              WHEN i.t IS NULL THEN 'unknown'
              WHEN NOT i.has_s10 THEN 'unknown'
              WHEN count(*) = 0 THEN 'unknown'
              WHEN bool_or(c.code = 'source_deleted') THEN 'stale'
              WHEN count(DISTINCT c.hash)
                   FILTER (WHERE c.code IN ('hash_match', 'hash_mismatch', 'version_match',
                                            'version_mismatch')) > 1 THEN 'ambiguous'
              WHEN bool_or(c.code IN ('hash_mismatch', 'version_mismatch')) THEN 'stale'
              WHEN bool_or(c.code IN ('hash_match', 'version_match')) THEN 'current'
              ELSE 'unknown'
            END AS source_state,
            CASE
              WHEN i.kind = 'unverifiable' THEN 'not_verifiable'
              WHEN i.kind IN ('content_mismatch', 'hash_ambiguous') THEN i.kind
              WHEN i.source_id IS NULL THEN 'no_source_id'
              WHEN i.t IS NULL THEN 'no_retrieval_time'
              WHEN NOT i.has_s10 THEN 'no_source_signal'
              WHEN count(*) = 0 THEN 'source_not_observed'
              WHEN bool_or(c.code = 'source_deleted') THEN 'source_deleted'
              WHEN count(DISTINCT c.hash)
                   FILTER (WHERE c.code IN ('hash_match', 'hash_mismatch', 'version_match',
                                            'version_mismatch')) > 1
                THEN 'multiple_sources'
              WHEN bool_or(c.code = 'hash_mismatch') THEN 'hash_mismatch'
              WHEN bool_or(c.code = 'version_mismatch') THEN 'version_mismatch'
              WHEN bool_or(c.code = 'hash_match') THEN 'hash_match'
              WHEN bool_or(c.code = 'version_match') THEN 'version_match'
              WHEN bool_or(c.code = 'no_item_hash') THEN 'no_item_hash'
              WHEN bool_or(c.code = 'no_published_hash') THEN 'no_published_hash'
              WHEN bool_or(c.code = 'source_level_n1') THEN 'source_level_n1'
              ELSE 'source_not_observed'
            END AS source_reason_code,
            (array_agg(CASE WHEN c.hash LIKE 'ver:%' THEN NULL ELSE c.hash END
                       ORDER BY c.rank, r.source_name))[1] AS published_hash,
            (array_agg(c.pub_version ORDER BY c.rank, r.source_name))[1] AS published_version,
            (array_agg(c.pub_level ORDER BY c.rank, r.source_name))[1] AS published_level,
            (array_agg(r.writer ORDER BY c.rank, r.source_name))[1] AS source_name,
            coalesce(bool_or(r.nxt_resync) FILTER (WHERE r.source_name = sc.flip), false)
              AS flip_resync,
            CASE WHEN sc.flip IS NULL
                 THEN coalesce(array_agg(r.cur_event) FILTER (WHERE r.cur_event IS NOT NULL),
                               '{}'::bigint[])
                 ELSE coalesce(array_agg(r.nxt_event) FILTER (WHERE r.source_name = sc.flip),
                               '{}'::bigint[]) END AS eids
          FROM jsonb_to_recordset(coalesce(rr.rows, '[]'::jsonb)) AS r (
                 source_name text, writer text, cur_event bigint, nxt_event bigint, cur_code text,
                 nxt_code text, nxt_play boolean, nxt_resync boolean, pub_hash text,
                 pub_version text, pub_level text, nxt_pub_hash text, nxt_pub_version text,
                 nxt_pub_level text)
          CROSS JOIN LATERAL (
            SELECT CASE WHEN r.source_name = sc.flip THEN r.nxt_code ELSE r.cur_code END AS code,
                   -- Compare key: the hash, or `ver:<version>` for a pipeline version comparison.
                   CASE WHEN (CASE WHEN r.source_name = sc.flip THEN r.nxt_code ELSE r.cur_code END)
                             IN ('version_match', 'version_mismatch')
                        THEN 'ver:' || (CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_version
                                             ELSE r.pub_version END)
                        WHEN r.source_name = sc.flip THEN r.nxt_pub_hash ELSE r.pub_hash END
                     AS hash,
                   CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_version ELSE r.pub_version END
                     AS pub_version,
                   CASE WHEN r.source_name = sc.flip THEN r.nxt_pub_level ELSE r.pub_level END
                     AS pub_level,
                   CASE CASE WHEN r.source_name = sc.flip THEN r.nxt_code ELSE r.cur_code END
                     WHEN 'source_deleted' THEN 0 WHEN 'hash_mismatch' THEN 1
                     WHEN 'hash_match' THEN 2 WHEN 'version_mismatch' THEN 1
                     WHEN 'version_match' THEN 2 WHEN 'no_item_hash' THEN 3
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
CREATE OR REPLACE FUNCTION "c6_slice"(
  p_tenant text, p_project text, p_environment text,
  p_from timestamptz, p_to timestamptz, p_agent bigint)
RETURNS TABLE (
  turn_id bigint, agent_id bigint, occurred_at timestamptz, context_item_id bigint,
  item_ref text, kind text, source_id text, source_key text, t timestamptz, source_state text,
  source_reason_code text, published_level text)
LANGUAGE sql STABLE AS $c6$
WITH sig AS (
  SELECT coalesce(bool_or(es.signal = 'S9'), false) AS has_s9,
         env_has_s10(p_tenant, p_project, p_environment, 'chunk') AS has_s10_document,
         env_has_s10(p_tenant, p_project, p_environment, 'record') AS has_s10_record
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
    WHERE k.source_id IS NOT NULL
      AND CASE item_event_kind(k.kind) WHEN 'record' THEN sig.has_s10_record
                                       ELSE sig.has_s10_document END
      AND e.tenant_id = p_tenant
      AND e.project_id = p_project AND e.environment_id = p_environment
      AND e.source_id = k.source_key AND e.kind = item_event_kind(k.kind)
  ) b
  GROUP BY k.kid
), classed AS MATERIALIZED (
  SELECT i.*,
         CASE WHEN i.t IS NULL THEN NULL
              ELSE coalesce((SELECT max(x) FROM unnest(b.arr) x WHERE x <= date_trunc('milliseconds', i.t) + interval '999 microseconds'),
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
    CASE item_event_kind(cls.kind) WHEN 'record' THEN sig.has_s10_record
                                   ELSE sig.has_s10_document END) v
  CROSS JOIN LATERAL unnest(cls.ids) u (id)
)
SELECT c.turn_id, c.agent_id, c.occurred_at, c.context_item_id, c.item_ref, c.kind,
       c.source_id, c.source_key, c.t, v.source_state, v.source_reason_code, v.published_level
FROM classed c
JOIN verdicts v ON v.id = c.context_item_id
$c6$;
--> statement-breakpoint
CREATE OR REPLACE VIEW "context_item_resolved" WITH (security_invoker = on) AS
SELECT ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, tc.id AS tool_call_id,
       ci.id AS context_item_id, ci.rank, ci.kind, ci.item_ref, ci.verifiable,
       tt.t,
       CASE WHEN tc.started_at IS NOT NULL THEN 'tool_call'
            WHEN tu.started_at IS NOT NULL THEN 'turn' END AS t_origin,
       tt.pipe,
       rc.chunk_ref,
       CASE WHEN NOT ci.verifiable THEN 'unverifiable'
            WHEN coalesce(cd.differs, false) THEN 'content_mismatch'
            WHEN rc.ambiguous THEN 'hash_ambiguous'
            ELSE ci.kind END AS verdict_kind,
       coalesce(nullif(ci.declared_c1 ->> 'ctxflow.source_id', ''), cs.source_id) AS source_id,
       coalesce(ci.source_key, cs.source_key) AS source_key,
       nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
       nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
       ci.evidence_ids AS item_evidence_ids, tc.evidence_ids AS call_evidence_ids,
       tu.method AS turn_method
FROM context_item ci
JOIN tool_call tc ON tc.id = ci.tool_call_id
JOIN turn tu ON tu.id = tc.turn_id
CROSS JOIN LATERAL (
  SELECT coalesce(tc.started_at, tu.started_at) AS t,
         date_trunc('milliseconds', coalesce(tc.started_at, tu.started_at)) + interval '999 microseconds' AS t_q,
         env_has_pipeline(ci.tenant_id, ci.project_id, ci.environment_id) AS pipe
  OFFSET 0 /* planner fence: computed once per item, not repeated in every probe below */) tt
LEFT JOIN LATERAL (
  SELECT true AS found FROM index_event e
  WHERE ci.text_hash IS NOT NULL AND tt.t IS NOT NULL AND e.tenant_id = ci.tenant_id AND e.project_id = ci.project_id AND e.environment_id = ci.environment_id
    AND e.chunk_id = ci.item_ref AND (e.origin = 'pipeline' OR NOT tt.pipe)
  ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) idm ON true
LEFT JOIN LATERAL (
  SELECT count(*)::int AS n, min(c.chunk_id) AS ref
  FROM (SELECT DISTINCT hh.chunk_id
        FROM (SELECT h.chunk_id, h.index_name FROM index_event h
              WHERE ci.text_hash IS NOT NULL AND tt.t IS NOT NULL AND idm.found IS NULL
                AND h.tenant_id = ci.tenant_id AND h.project_id = ci.project_id AND h.environment_id = ci.environment_id AND h.text_hash = ci.text_hash AND h.observed_at <= tt.t_q
                AND (h.origin = 'pipeline' OR NOT tt.pipe)
              OFFSET 0 /* planner fence: look the hash up, do not walk the chunk index */) hh
        WHERE (SELECT l.op <> 'delete' AND l.text_hash = ci.text_hash FROM index_event l
               WHERE l.tenant_id = ci.tenant_id AND l.project_id = ci.project_id AND l.environment_id = ci.environment_id AND l.index_name = hh.index_name AND l.chunk_id = hh.chunk_id
                 AND l.observed_at <= tt.t_q AND (l.origin = 'pipeline' OR NOT tt.pipe)
               ORDER BY l.observed_at DESC, l.id DESC LIMIT 1)) c) hr ON true
LEFT JOIN LATERAL (
  SELECT w.text_hash IS NOT NULL AND w.text_hash <> ci.text_hash AS differs
  FROM index_event w
  WHERE ci.text_hash IS NOT NULL AND tt.t IS NOT NULL AND w.tenant_id = ci.tenant_id AND w.project_id = ci.project_id AND w.environment_id = ci.environment_id
    AND w.chunk_id = ci.item_ref AND w.origin <> 'observer' AND w.observed_at <= tt.t_q
    AND w.op <> 'delete'
  ORDER BY w.observed_at DESC, w.id DESC LIMIT 1) cd ON true
CROSS JOIN LATERAL (
  SELECT CASE WHEN ci.text_hash IS NULL OR tt.t IS NULL OR idm.found THEN ci.item_ref
              WHEN hr.n = 1 THEN hr.ref ELSE ci.item_ref END AS chunk_ref,
         (ci.text_hash IS NOT NULL AND tt.t IS NOT NULL AND idm.found IS NULL
          AND hr.n > 1) AS ambiguous) rc
LEFT JOIN LATERAL (
  SELECT e.source_id,
         CASE WHEN e.origin = 'pipeline' THEN e.source_id ELSE bound_key(e.source_id) END
           AS source_key
  FROM index_event e
  WHERE tt.t IS NOT NULL
    AND (nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') IS NULL OR ci.source_key IS NULL)
    AND e.tenant_id = ci.tenant_id AND e.project_id = ci.project_id AND e.environment_id = ci.environment_id AND e.chunk_id = rc.chunk_ref AND e.observed_at <= tt.t_q
    AND e.op <> 'delete' AND e.source_id IS NOT NULL AND (e.origin = 'pipeline' OR NOT tt.pipe)
  ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cs ON true;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION "chunk_ref_of"(
  p_tenant text, p_project text, p_environment text, p_item_ref text, p_text_hash text,
  p_t timestamptz)
RETURNS text
LANGUAGE sql STABLE AS $ref$
SELECT CASE
  WHEN p_text_hash IS NULL OR p_t IS NULL THEN p_item_ref
  WHEN EXISTS (SELECT 1 FROM index_event e
               WHERE e.tenant_id = p_tenant AND e.project_id = p_project
                 AND e.environment_id = p_environment AND e.chunk_id = p_item_ref
                 AND (e.origin = 'pipeline' OR NOT (SELECT env_has_pipeline(p_tenant, p_project, p_environment)))) THEN p_item_ref
  ELSE coalesce((
    SELECT CASE WHEN count(*) = 1 THEN min(c.chunk_id) END
    FROM (SELECT DISTINCT h.chunk_id FROM index_event h
          WHERE h.tenant_id = p_tenant AND h.project_id = p_project
            AND h.environment_id = p_environment AND h.text_hash = p_text_hash
            AND h.observed_at <= date_trunc('milliseconds', p_t) + interval '999 microseconds' AND (h.origin = 'pipeline' OR NOT (SELECT env_has_pipeline(p_tenant, p_project, p_environment)))
            AND (SELECT l.op <> 'delete' AND l.text_hash = p_text_hash FROM index_event l
                 WHERE l.tenant_id = p_tenant AND l.project_id = p_project
                   AND l.environment_id = p_environment AND l.index_name = h.index_name
                   AND l.chunk_id = h.chunk_id AND l.observed_at <= date_trunc('milliseconds', p_t) + interval '999 microseconds'
                   AND (l.origin = 'pipeline' OR NOT (SELECT env_has_pipeline(p_tenant, p_project, p_environment)))
                 ORDER BY l.observed_at DESC, l.id DESC LIMIT 1)) c),
    p_item_ref)
END
$ref$;
