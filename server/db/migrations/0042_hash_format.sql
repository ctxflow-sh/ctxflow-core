-- Keyed values (ADR-014, edge d378030): a value derived with the customer key leaves as
-- `k:<key id>:<hex>`; a plain sha256 has no prefix. Two hashes in different formats (plain and
-- keyed, or keyed with two key ids) say nothing about each other: they are NOT comparable, never
-- a mismatch. `hash_scheme` names the format (`''` plain, the key id when keyed) and
-- `hashes_comparable` is true only for two hashes of the same format.
--   * `lineage_verdict`: C6 compares a hash only with one of its format; otherwise the pipeline
--     compares versions, and the rest is `unknown` with the new reason `hash_not_comparable`.
--     The C1 agreement and conflict (`verified`) ignore hashes of another format.
--   * `context_item_resolved`: `content_mismatch` only when both text hashes have one format (an
--     equality join, as the hash fallback of `chunk_ref_of`, never matches across formats).
--   * `source_change_lag`: the lag is measurable only when the index has hashes of the source
--     event's format; the new last column `unmeasurable_reason` says `hash_not_comparable`.
-- Same-format data gives the same verdicts as before.
CREATE FUNCTION "hash_scheme"(p_hash text)
RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $hs$
SELECT CASE WHEN p_hash IS NULL THEN NULL
            WHEN p_hash LIKE 'k:%:%' THEN 'k:' || split_part(p_hash, ':', 2)
            ELSE '' END
$hs$;
--> statement-breakpoint
CREATE FUNCTION "hashes_comparable"(p_a text, p_b text)
RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $hc$
SELECT coalesce(hash_scheme(p_a) = hash_scheme(p_b), false)
$hc$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "hash_scheme"(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "hash_scheme"(text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "hashes_comparable"(text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "hashes_comparable"(text, text) TO ctxflow_app;
--> statement-breakpoint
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
                         AND e.observed_at <= i0.t AND e.op <> 'delete'
                         AND (e.origin = 'pipeline' OR NOT i0.pipe)
                       ORDER BY e.observed_at DESC, e.id DESC LIMIT 1)) AS eff_version
      FROM (SELECT p_tenant AS tenant_id, p_project AS project_id, p_environment AS environment_id,
             p_kind AS kind, p_item_ref AS item_ref, p_source_id AS source_id,
             p_source_key AS source_key, p_span_hash AS span_hash,
             p_span_version AS span_version,
             env_has_pipeline(p_tenant, p_project, p_environment) AS pipe,
             p_t AS t, p_has_s9 AS has_s9,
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
            AND hashes_comparable(cur.source_hash, i.span_hash) AND cur.source_hash = i.span_hash
            AND (i.source_id IS NULL OR cur.source_id = i.source_id)
            AND (i.span_version IS NULL OR cur.source_version = i.span_version)) AS c1_agree,
           (cur.event_id IS NOT NULL AND NOT cur.deleted
            AND ((i.span_hash IS NOT NULL AND cur.source_hash IS NOT NULL
                  AND hashes_comparable(cur.source_hash, i.span_hash)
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
        AND e.index_name = n.index_name AND e.observed_at <= i.t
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
        AND e.index_name = n.index_name AND e.observed_at > i.t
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
                  AND i.kind NOT IN ('unverifiable', 'content_mismatch', 'hash_ambiguous')
                  AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
                  AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key) n
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key
              AND e.source_name = n.source_name AND e.observed_at <= i.t
            ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin,
                   coalesce(e.since, e.observed_at - make_interval(secs => e.poll_interval_s),
                            e.observed_at) AS window_start
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id
        AND (e.origin = 'pipeline' OR NOT i.pipe) AND e.source_id = i.source_key
              AND e.source_name = n.source_name AND e.observed_at > i.t
            ORDER BY e.observed_at, e.id LIMIT 1) nxt ON true
          CROSS JOIN LATERAL (
            SELECT
              CASE WHEN cur.event_id IS NULL THEN 'source_not_observed'
                   WHEN cur.deleted THEN 'source_deleted'
                   WHEN cur.origin = 'pipeline'
                        AND (cur.source_hash IS NULL OR v.h IS NULL
                             OR NOT hashes_comparable(cur.source_hash, v.h))
                        AND cur.version IS NOT NULL AND cur.version <> 'unversioned'
                        AND i.eff_version IS NOT NULL AND i.eff_version <> 'unversioned'
                     THEN CASE WHEN cur.version = i.eff_version THEN 'version_match'
                               ELSE 'version_mismatch' END
                   WHEN cur.level = 'N1' AND cur.origin = 'observer' THEN 'source_level_n1'
                   WHEN cur.source_hash IS NULL THEN 'no_published_hash'
                   WHEN v.h IS NULL THEN 'no_item_hash'
                   WHEN NOT hashes_comparable(cur.source_hash, v.h) THEN 'hash_not_comparable'
                   WHEN cur.source_hash = v.h THEN 'hash_match'
                   ELSE 'hash_mismatch' END AS cur_code,
              CASE WHEN nxt.event_id IS NULL THEN NULL
                   WHEN nxt.deleted THEN 'source_deleted'
                   WHEN nxt.origin = 'pipeline'
                        AND (nxt.source_hash IS NULL OR v.h IS NULL
                             OR NOT hashes_comparable(nxt.source_hash, v.h))
                        AND nxt.version IS NOT NULL AND nxt.version <> 'unversioned'
                        AND i.eff_version IS NOT NULL AND i.eff_version <> 'unversioned'
                     THEN CASE WHEN nxt.version = i.eff_version THEN 'version_match'
                               ELSE 'version_mismatch' END
                   WHEN nxt.level = 'N1' AND nxt.origin = 'observer' THEN 'source_level_n1'
                   WHEN nxt.source_hash IS NULL THEN 'no_published_hash'
                   WHEN v.h IS NULL THEN 'no_item_hash'
                   WHEN NOT hashes_comparable(nxt.source_hash, v.h) THEN 'hash_not_comparable'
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
              WHEN bool_or(c.code = 'hash_not_comparable') THEN 'hash_not_comparable'
              WHEN bool_or(c.code = 'no_item_hash') THEN 'no_item_hash'
              WHEN bool_or(c.code = 'no_published_hash') THEN 'no_published_hash'
              WHEN bool_or(c.code = 'source_level_n1') THEN 'source_level_n1'
              ELSE 'source_not_observed'
            END AS source_reason_code,
            (array_agg(CASE WHEN c.hash LIKE 'ver:%' THEN NULL ELSE c.hash END
                       ORDER BY c.rank, r.source_name))[1] AS published_hash,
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
                     WHEN 'hash_not_comparable' THEN 3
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
                AND h.tenant_id = ci.tenant_id AND h.project_id = ci.project_id AND h.environment_id = ci.environment_id AND h.text_hash = ci.text_hash AND h.observed_at <= tt.t
                AND (h.origin = 'pipeline' OR NOT tt.pipe)
              OFFSET 0 /* planner fence: look the hash up, do not walk the chunk index */) hh
        WHERE (SELECT l.op <> 'delete' AND l.text_hash = ci.text_hash FROM index_event l
               WHERE l.tenant_id = ci.tenant_id AND l.project_id = ci.project_id AND l.environment_id = ci.environment_id AND l.index_name = hh.index_name AND l.chunk_id = hh.chunk_id
                 AND l.observed_at <= tt.t AND (l.origin = 'pipeline' OR NOT tt.pipe)
               ORDER BY l.observed_at DESC, l.id DESC LIMIT 1)) c) hr ON true
LEFT JOIN LATERAL (
  SELECT w.text_hash IS NOT NULL AND hashes_comparable(w.text_hash, ci.text_hash)
         AND w.text_hash <> ci.text_hash AS differs
  FROM index_event w
  WHERE ci.text_hash IS NOT NULL AND tt.t IS NOT NULL AND w.tenant_id = ci.tenant_id AND w.project_id = ci.project_id AND w.environment_id = ci.environment_id
    AND w.chunk_id = ci.item_ref AND w.origin <> 'observer' AND w.observed_at <= tt.t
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
    AND e.tenant_id = ci.tenant_id AND e.project_id = ci.project_id AND e.environment_id = ci.environment_id AND e.chunk_id = rc.chunk_ref AND e.observed_at <= tt.t
    AND e.op <> 'delete' AND e.source_id IS NOT NULL AND (e.origin = 'pipeline' OR NOT tt.pipe)
  ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cs ON true;
--> statement-breakpoint
CREATE OR REPLACE VIEW "source_change_lag" WITH (security_invoker = on) AS
SELECT
  s.tenant_id, s.project_id, s.environment_id, s.source_name, s.source_id,
  s.id AS source_event_id, s.op, s.level,
  s.observed_at AS changed_at,
  m.measurable,
  m.matched_at,
  CASE WHEN m.matched_at IS NOT NULL
       THEN greatest(0, extract(epoch FROM m.matched_at - s.observed_at))::float8 END AS lag_s,
  (extract(epoch FROM s.observed_at - coalesce(s.since, s.observed_at - make_interval(secs => s.poll_interval_s), s.observed_at))
   + coalesce(m.index_window_s, 0))::float8 AS uncertainty_s,
  -- Why a change with a hash is not measurable: the index has hashes of the source, in another
  -- format only (null otherwise).
  CASE WHEN NOT m.measurable AND s.op <> 'delete' AND s.source_hash IS NOT NULL
            AND coalesce(ih.has_hash, false)
            AND NOT (hash_scheme(s.source_hash) = ANY (ih.schemes))
       THEN 'hash_not_comparable' END AS unmeasurable_reason
FROM source_event s
LEFT JOIN (SELECT DISTINCT tenant_id, project_id, environment_id FROM index_event
           WHERE source_hash IS NOT NULL) eh
  ON eh.tenant_id = s.tenant_id AND eh.project_id = s.project_id
 AND eh.environment_id = s.environment_id
LEFT JOIN (SELECT tenant_id, project_id, environment_id, source_id,
                  bool_or(source_hash IS NOT NULL) AS has_hash,
                  array_agg(DISTINCT hash_scheme(source_hash))
                    FILTER (WHERE source_hash IS NOT NULL) AS schemes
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
            AND (ih.source_id IS NULL
                 OR (ih.has_hash AND hash_scheme(s.source_hash) = ANY (ih.schemes)))) AS ok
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
-- Only what an observer saw: the pipeline reads a source when it runs, not when it changed, so
-- source-to-index lag cannot be measured from it (ADR-013), and it is not approximated.
WHERE NOT s.resync AND s.origin = 'observer';
--> statement-breakpoint
-- Guard: the functions are SECURITY INVOKER and only the app role may run them; the views keep
-- `security_invoker`.
DO $$
DECLARE
  f text;
BEGIN
  FOREACH f IN ARRAY ARRAY['hash_scheme', 'hashes_comparable', 'lineage_verdict'] LOOP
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
  FOREACH f IN ARRAY ARRAY['context_item_resolved', 'source_change_lag', 'context_item_lineage'] LOOP
    IF NOT EXISTS (
      SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      WHERE n.nspname = 'public' AND c.relname = f AND c.relkind = 'v'
        AND 'security_invoker=on' = ANY (c.reloptions)) THEN
      RAISE EXCEPTION '%: view without security_invoker', f;
    END IF;
  END LOOP;
END $$;
