ALTER TABLE "context_item" ADD COLUMN "text_hash" text;--> statement-breakpoint
ALTER TABLE "context_item" ADD COLUMN "verifiable" boolean DEFAULT true NOT NULL;--> statement-breakpoint
ALTER TABLE "context_item" ADD COLUMN "identified" boolean DEFAULT true NOT NULL;--> statement-breakpoint
ALTER TABLE "index_event" ADD COLUMN "origin" text DEFAULT 'observer' NOT NULL;--> statement-breakpoint
ALTER TABLE "source_event" ADD COLUMN "origin" text DEFAULT 'observer' NOT NULL;--> statement-breakpoint
CREATE INDEX "index_event_text_hash_idx" ON "index_event" USING btree ("tenant_id","project_id","environment_id","text_hash","observed_at") WHERE "index_event"."text_hash" is not null;--> statement-breakpoint
ALTER TABLE "index_event" ADD CONSTRAINT "index_event_origin_ck" CHECK ("index_event"."origin" in ('observer', 'pipeline'));--> statement-breakpoint
ALTER TABLE "source_event" ADD CONSTRAINT "source_event_origin_ck" CHECK ("source_event"."origin" in ('observer', 'pipeline'));
--> statement-breakpoint
-- Index and source from the pipeline (ADR-013, M13 T10). The tables `index_event` and
-- `source_event` keep their shape and gain `origin` (above): the pipeline events are rows like the
-- observer's, exact (no `since`, no poll interval, no `resync`), so every reader of C4, C6 and the
-- data views works on them unchanged, with these differences:
--   * `lineage_verdict` (same signature): an item of kind `unverifiable` is `unknown` with the
--     reason `not_verifiable` in C4 and C6; a pipeline source event with no hash on either side
--     (no customer key) compares VERSIONS (`version_match` / `version_mismatch`), never
--     `unversioned`; the observer rules (hash only, level N1) are as they were.
--   * `c6_turn_items` and `context_item_lineage` give it the chunk the item is (`chunk_ref_of`:
--     its id, else the chunk written with the same HMAC text hash) and `unverifiable` for an item
--     that cannot be checked.
-- The chunk id a retrieved item stands for (ADR-013): its own id; when no event of the environment
-- has that id and the item carries the HMAC text hash of what the store returned, the chunk
-- written with the same hash (the newest write that is not a delete); else its own id. Same
-- result for a given item and history, `STABLE`, `SECURITY INVOKER` (RLS applies).
CREATE FUNCTION "chunk_ref_of"(
  p_tenant text, p_project text, p_environment text, p_item_ref text, p_text_hash text)
RETURNS text
LANGUAGE sql STABLE AS $ref$
SELECT CASE
  WHEN p_text_hash IS NULL THEN p_item_ref
  WHEN EXISTS (SELECT 1 FROM index_event e
               WHERE e.tenant_id = p_tenant AND e.project_id = p_project
                 AND e.environment_id = p_environment AND e.chunk_id = p_item_ref) THEN p_item_ref
  ELSE coalesce((SELECT h.chunk_id FROM index_event h
                 WHERE h.tenant_id = p_tenant AND h.project_id = p_project
                   AND h.environment_id = p_environment AND h.text_hash = p_text_hash
                   AND h.op <> 'delete'
                 ORDER BY h.observed_at DESC, h.id DESC LIMIT 1), p_item_ref)
END
$ref$;
--> statement-breakpoint
-- `source_key` of an id: the id itself, or `sha256:<hex>` of a long one (`boundKey` in
-- `server/normalize/keys.ts`, as `source_event.source_id` stores it).
CREATE FUNCTION "bound_key"(p_value text)
RETURNS text
LANGUAGE sql IMMUTABLE AS $bk$
SELECT CASE WHEN p_value IS NULL THEN NULL
            WHEN length(p_value) <= 256 AND p_value NOT LIKE 'sha256:%' THEN p_value
            ELSE 'sha256:' || encode(sha256(convert_to(p_value, 'UTF8')), 'hex') END
$bk$;
--> statement-breakpoint
-- The `source_id` the pipeline wrote for the chunk an item is, as of t (its newest write that is
-- not a delete); NULL when none, or when the item has no time.
CREATE FUNCTION "chunk_source_at"(
  p_tenant text, p_project text, p_environment text, p_item_ref text, p_text_hash text,
  p_t timestamptz)
RETURNS text
LANGUAGE sql STABLE AS $cs$
SELECT e.source_id FROM index_event e
WHERE p_t IS NOT NULL AND e.tenant_id = p_tenant AND e.project_id = p_project
  AND e.environment_id = p_environment
  AND e.chunk_id = chunk_ref_of(p_tenant, p_project, p_environment, p_item_ref, p_text_hash)
  AND e.observed_at <= p_t AND e.op <> 'delete' AND e.source_id IS NOT NULL
ORDER BY e.observed_at DESC, e.id DESC LIMIT 1
$cs$;
--> statement-breakpoint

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
FROM (SELECT p_tenant AS tenant_id, p_project AS project_id, p_environment AS environment_id,
             p_kind AS kind, p_item_ref AS item_ref, p_source_id AS source_id,
             p_source_key AS source_key, p_span_hash AS span_hash,
             p_span_version AS span_version,
             -- The version the item stands for: the one it declares, else the one of the chunk the
             -- index (the pipeline) says was written under its id at t.
             coalesce(p_span_version,
                      (SELECT e.source_version FROM index_event e
                       WHERE e.tenant_id = p_tenant AND e.project_id = p_project
                         AND e.environment_id = p_environment AND e.chunk_id = p_item_ref
                         AND e.observed_at <= p_t AND e.op <> 'delete'
                       ORDER BY e.observed_at DESC, e.id DESC LIMIT 1)) AS eff_version,
             p_t AS t, p_has_s9 AS has_s9,
             p_has_s10 AS has_s10) i
CROSS JOIN LATERAL (
  SELECT
    CASE
      WHEN i.kind = 'unverifiable' THEN 'unknown'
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
                  AND i.kind <> 'unverifiable'
                  AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
                  AND e.environment_id = i.environment_id AND e.source_id = i.source_key) n
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin
            FROM source_event e
            WHERE e.tenant_id = i.tenant_id AND e.project_id = i.project_id
              AND e.environment_id = i.environment_id AND e.source_id = i.source_key
              AND e.source_name = n.source_name AND e.observed_at <= i.t
            ORDER BY e.observed_at DESC, e.id DESC LIMIT 1) cur ON true
          LEFT JOIN LATERAL (
            SELECT e.id AS event_id, e.op = 'delete' AS deleted, e.resync, e.source_hash,
                   e.version, e.level, e.origin,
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
CREATE OR REPLACE FUNCTION "c6_turn_items"(p_turn bigint)
RETURNS TABLE (
  context_item_id bigint, tool_call_id bigint, item_ref text, kind text, source_id text,
  source_key text, span_hash text, span_version text, t timestamptz,
  item_evidence_ids bigint[], call_evidence_ids bigint[])
LANGUAGE sql STABLE AS $items$
-- The items C6 judges in a turn: ONE per item_ref (the twin items of a client and a server call
-- count once): the one that declares the most (source id, then source hash), else the lowest id.
-- A synthesized turn (`trace-root`) with no client call has none.
-- The single place of this rule: c6_slice, the omission branch and the availability checks use it.
SELECT DISTINCT ON (y.item_ref) y.*
FROM (
  -- `item_ref` is the chunk the item is: its id, or the chunk written with the same HMAC text hash
  -- when the id matches none (`chunk_ref_of`); `kind` is `unverifiable` for an item that cannot be
  -- checked (ADR-013): C4 and C6 are `unknown` / `not_verifiable` for it, never current or stale.
  SELECT ci.id AS context_item_id, ci.tool_call_id,
         chunk_ref_of(ci.tenant_id, ci.project_id, ci.environment_id, ci.item_ref,
                      ci.text_hash) AS item_ref,
         CASE WHEN ci.verifiable THEN ci.kind ELSE 'unverifiable' END AS kind,
         -- The source of the item: the one it declares, else the one the pipeline wrote for the chunk
         -- (the read side of ADR-013 carries ids and hashes, not C1).
         coalesce(nullif(ci.declared_c1 ->> 'ctxflow.source_id', ''),
                  chunk_source_at(ci.tenant_id, ci.project_id, ci.environment_id,
                                  ci.item_ref, ci.text_hash,
                                  coalesce(tc.started_at, tu.started_at))) AS source_id,
         coalesce(ci.source_key,
                  bound_key(chunk_source_at(ci.tenant_id, ci.project_id, ci.environment_id,
                                            ci.item_ref, ci.text_hash,
                                            coalesce(tc.started_at, tu.started_at)))) AS source_key,
         nullif(ci.declared_c1 ->> 'ctxflow.source_hash', '') AS span_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS span_version,
         coalesce(tc.started_at, tu.started_at) AS t,
         ci.evidence_ids AS item_evidence_ids, tc.evidence_ids AS call_evidence_ids
  FROM turn tu
  JOIN tool_call tc ON tc.turn_id = tu.id
  JOIN context_item ci ON ci.tool_call_id = tc.id
  WHERE tu.id = p_turn
    AND (tu.method <> 'trace-root'
         OR EXISTS (SELECT 1 FROM tool_call k WHERE k.turn_id = tu.id AND k.side = 'client'))
) y
ORDER BY y.item_ref, (y.source_id IS NULL), (y.span_hash IS NULL), y.context_item_id
$items$;
--> statement-breakpoint
CREATE OR REPLACE VIEW "context_item_lineage" WITH (security_invoker = on) AS
SELECT
  i.tenant_id, i.project_id, i.environment_id, i.turn_id, i.tool_call_id, i.context_item_id,
  i.rank, i.kind, i.item_ref, i.t, i.t_origin,
  v.validity, v.validity_reason_code, v.source_state, v.source_reason_code,
  v.published_hash, v.published_version, v.published_level, v.source_name,
  v.hash_origin, v.confidence, v.index_names, v.index_event_ids, v.source_event_ids,
  v.index_evidence_ids, v.source_evidence_ids,
  n.observed_at AS latest_observed_at, n.version AS latest_version,
  n.source_hash AS latest_hash, n.deleted AS latest_deleted, n.level AS latest_level
FROM (
  SELECT ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, tc.id AS tool_call_id,
         ci.id AS context_item_id, ci.rank, ci.kind, ci.item_ref,
         chunk_ref_of(ci.tenant_id, ci.project_id, ci.environment_id, ci.item_ref,
                      ci.text_hash) AS chunk_ref,
         ci.verifiable,
         coalesce(tc.started_at, tu.started_at) AS t,
         CASE WHEN tc.started_at IS NOT NULL THEN 'tool_call'
              WHEN tu.started_at IS NOT NULL THEN 'turn' END AS t_origin,
         coalesce(nullif(ci.declared_c1 ->> 'ctxflow.source_id', ''),
                  chunk_source_at(ci.tenant_id, ci.project_id, ci.environment_id, ci.item_ref,
                                  ci.text_hash, coalesce(tc.started_at, tu.started_at)))
           AS source_id,
         coalesce(ci.source_key,
                  bound_key(chunk_source_at(ci.tenant_id, ci.project_id, ci.environment_id,
                                            ci.item_ref, ci.text_hash,
                                            coalesce(tc.started_at, tu.started_at)))) AS source_key,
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
CROSS JOIN LATERAL lineage_verdict(i.tenant_id, i.project_id, i.environment_id,
  CASE WHEN i.verifiable THEN i.kind ELSE 'unverifiable' END,
  i.chunk_ref, i.source_id, i.source_key, i.span_hash, i.span_version, i.t, i.has_s9,
  i.has_s10) v
LEFT JOIN LATERAL (
  SELECT e.observed_at, e.op = 'delete' AS deleted, e.level,
         CASE WHEN e.op = 'delete' THEN NULL ELSE e.version END AS version,
         CASE WHEN e.op = 'delete' OR e.level = 'N1' THEN NULL ELSE e.source_hash END AS source_hash
  FROM source_event e
  WHERE i.source_key IS NOT NULL AND i.has_s10
    AND e.tenant_id = i.tenant_id AND e.project_id = i.project_id
    AND e.environment_id = i.environment_id AND e.source_id = i.source_key
  ORDER BY e.observed_at DESC, e.id DESC LIMIT 1
) n ON true;
--> statement-breakpoint
-- The data views read both origins. `chunk_interval` exposes the origin; the lag from source to
-- index is measured from observers only.
CREATE OR REPLACE VIEW "chunk_interval" WITH (security_invoker = on) AS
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
       e.resync, e.level, e.evidence_ids, e.origin
FROM index_event e
WINDOW w AS (PARTITION BY e.tenant_id, e.project_id, e.environment_id, e.index_name, e.chunk_id
             ORDER BY e.observed_at, e.id);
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
-- Only what an observer saw: the pipeline reads a source when it runs, not when it changed, so
-- source-to-index lag cannot be measured from it (ADR-013), and it is not approximated.
WHERE NOT s.resync AND s.origin = 'observer';
--> statement-breakpoint
-- Items with no id of their own are items of the turn, not chunks of the catalog nor identified
-- items of M3 and M8 (`context_item.identified`).
CREATE OR REPLACE VIEW "consulted_item" WITH (security_invoker = on) AS
SELECT
  x.tenant_id,
  x.project_id,
  x.environment_id,
  x.turn_id,
  x.context_item_id,
  x.kind,
  x.item_ref,
  x.source_id,
  x.source_md5,
  x.source_version,
  x.retrieved_at,
  (x.rn = 1) AS first_in_turn,
  u.assessed,
  u.used
FROM (
  SELECT
    ci.tenant_id,
    ci.project_id,
    ci.environment_id,
    tc.turn_id,
    ci.id AS context_item_id,
    ci.kind,
    ci.item_ref,
    nullif(ci.declared_c1 ->> 'ctxflow.source_id', '') AS source_id,
    ci.source_md5,
    nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS source_version,
    -- Turn start; the creation time of the item when the turn has no start time.
    coalesce(t.started_at, ci.created_at) AS retrieved_at,
    -- Quals on the PARTITION BY columns (tenant, project, environment, source_md5) are pushed down.
    row_number() OVER (
      PARTITION BY ci.tenant_id, ci.project_id, ci.environment_id, tc.turn_id, ci.item_ref,
        nullif(ci.declared_c1 ->> 'ctxflow.source_id', ''), ci.source_md5
      ORDER BY ci.id
    ) AS rn
  FROM "context_item" ci
  JOIN "tool_call" tc ON tc.id = ci.tool_call_id
  JOIN "turn" t ON t.id = tc.turn_id
  -- An item with no id of its own (ADR-013) is no chunk of the catalog.
  WHERE ci.identified
) x
CROSS JOIN LATERAL (
  SELECT
    (count(*) > 0)::int AS assessed,
    coalesce(bool_or(ua.used)::int, 0) AS used
  FROM "usage_assessment" ua
  WHERE ua.turn_id = x.turn_id
    AND ua.item_ref = x.item_ref
    AND ua.scoring_method = 'lexical-overlap-v1'
) u;
--> statement-breakpoint
CREATE OR REPLACE VIEW "metric_m3" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, 'M3'::text AS metric,
       t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       x.numerator, x.denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT (count(*) FILTER (WHERE calls.has_items))::bigint AS numerator,
         count(*)::bigint AS denominator
  FROM (
    SELECT EXISTS (SELECT 1 FROM context_item i WHERE i.tool_call_id = c.id AND i.identified)
        OR EXISTS (SELECT 1 FROM tool_call w JOIN context_item i ON i.tool_call_id = w.id
                   WHERE w.turn_id = c.turn_id AND w.pair_id = c.pair_id
                     AND w.side <> c.side AND i.identified) AS has_items
    FROM tool_call c
    WHERE c.turn_id = t.id AND c.kind = 'retrieval'
      AND NOT (c.side = 'client' AND EXISTS (
            SELECT 1 FROM tool_call s
            WHERE s.turn_id = c.turn_id AND s.pair_id = c.pair_id
              AND s.side = 'server' AND s.kind = 'retrieval'))
  ) calls
) x
WHERE x.denominator > 0;
--> statement-breakpoint
CREATE OR REPLACE VIEW "metric_m8" WITH (security_invoker = on) AS
SELECT t.tenant_id, t.project_id, t.environment_id, m.metric, t.id AS turn_id, t.agent_id,
       coalesce(t.started_at, t.ended_at, t.created_at) AS occurred_at,
       m.numerator, m.denominator
FROM turn t
CROSS JOIN LATERAL (
  SELECT count(*) AS n_rows,
         coalesce(bool_and(coalesce(a.complete, false)), false) AS is_complete,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NOT NULL))::bigint
           AS linked_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NOT NULL
                             AND a.used))::bigint AS used_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL AND a.context_item_id IS NULL))::bigint
           AS unlinked_n,
         (count(*) FILTER (WHERE a.score IS NOT NULL))::bigint AS scored_n
  FROM usage_assessment a
  WHERE a.turn_id = t.id AND a.scoring_method = 'lexical-overlap-v1'
) u
CROSS JOIN LATERAL (
  SELECT count(DISTINCT i.item_ref)::bigint AS n
  FROM tool_call c JOIN context_item i ON i.tool_call_id = c.id
  WHERE c.turn_id = t.id AND u.n_rows > 0 AND i.identified
) r
CROSS JOIN LATERAL (
  VALUES ('M8'::text, u.used_n, u.linked_n, u.is_complete AND u.linked_n > 0),
         ('M8_SCORED', u.linked_n, r.n, u.is_complete AND r.n > 0),
         ('M8_COMPLETE', CASE WHEN u.is_complete THEN 1::bigint ELSE 0::bigint END, 1::bigint, true),
         ('M8_UNLINKED', u.unlinked_n, u.scored_n, u.scored_n > 0)
) m(metric, numerator, denominator, emit)
WHERE u.n_rows > 0 AND m.emit;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "chunk_ref_of"(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "chunk_ref_of"(text, text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "bound_key"(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "bound_key"(text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "chunk_source_at"(text, text, text, text, text, timestamptz) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "chunk_source_at"(text, text, text, text, text, timestamptz)
  TO ctxflow_app;
