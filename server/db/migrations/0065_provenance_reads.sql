-- 7-3: reads of the provenance graph. DEPLOY OFF HOURS: the two `context_item` indexes block writes to
-- `context_item` while they build (the migrator runs in one transaction; precedent: 0060 and 0021), and
-- `call_operation_app_idx` is dropped and rebuilt with a new predicate.
--
-- Objects: `pipeline.ref` (stable id of a run in a URL; the normalizer sets it, the backfill below fills
-- the old rows with the formula of 0051, `server/utils/ref.ts`), the indexes of the reads, the view
-- `artifact_collision` (ADR-019 rule 12), the function `artifact_of_item` (contract C-1 of 7-1), the
-- bounded walk `provenance_walk`, `artifact_consumers` (the items that received an artifact: the
-- last hop of the forward walk) and the view `pipeline_run_list` (declared runs and runs of a trace).
-- Every function and view joins by the full chain key, is SECURITY INVOKER and is read-only for the app.
-- `step_superseded` (7-2b) is only read here. Expand/contract: the code of the previous release does not
-- set `pipeline.ref`, so its pipeline upserts fail (NOT NULL) and retry until the new release runs; ingest
-- is not affected (it writes the ledger).
DROP INDEX "call_operation_app_idx";--> statement-breakpoint
ALTER TABLE "pipeline" ADD COLUMN "ref" text;--> statement-breakpoint
ALTER TABLE "pipeline" NO FORCE ROW LEVEL SECURITY;--> statement-breakpoint
UPDATE "pipeline" SET "ref" = translate(
  encode(
    substring(
      sha256(convert_to("environment_id", 'UTF8') || decode('00', 'hex') || convert_to("pipeline_ref", 'UTF8'))
      from 1 for 16
    ),
    'base64'
  ),
  '+/=', '-_'
);--> statement-breakpoint
ALTER TABLE "pipeline" FORCE ROW LEVEL SECURITY;--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                 WHERE n.nspname = 'public' AND c.relname = 'pipeline'
                   AND c.relrowsecurity AND c.relforcerowsecurity) THEN
    RAISE EXCEPTION 'pipeline: row level security is not enforced';
  END IF;
END $$;--> statement-breakpoint
ALTER TABLE "pipeline" ALTER COLUMN "ref" SET NOT NULL;--> statement-breakpoint
CREATE UNIQUE INDEX "pipeline_ref_uq" ON "pipeline" USING btree ("tenant_id","project_id","environment_id","ref");--> statement-breakpoint
CREATE INDEX "step_started_idx" ON "step" USING btree ("tenant_id","project_id","environment_id","started_at");--> statement-breakpoint
CREATE INDEX "context_item_item_ref_idx" ON "context_item" USING btree ("tenant_id","project_id","environment_id","item_ref") WHERE "context_item"."identified";--> statement-breakpoint
CREATE INDEX "context_item_text_hash_idx" ON "context_item" USING btree ("tenant_id","project_id","environment_id","text_hash") WHERE "context_item"."text_hash" is not null;--> statement-breakpoint
CREATE INDEX "call_operation_app_idx" ON "call_operation" USING btree ("tenant_id","project_id","environment_id","started_at") WHERE "call_operation"."turn_id" is null and "call_operation"."step_span_ref" is null;
--> statement-breakpoint
-- `artifact_plain_match` (0064) again with the same columns and the same rules, written so the planner can
-- look a plain value up by its version id: one LATERAL per plain row instead of a CTE and an aggregate over
-- every plain value of the project. The reads of 7-3 resolve a handful of edges at a time
-- (`artifact_edge_resolved` by `edge_id`); the old text made every one of them match every plain value.
CREATE OR REPLACE VIEW "artifact_plain_match" WITH (security_invoker = on) AS
SELECT v.tenant_id, v.project_id, v.environment_id, a.id AS plain_artifact_id,
       v.id AS plain_version_id, a.artifact_ref, b.basis,
       CASE WHEN t.candidates = 1 THEN 'kind'
            WHEN t.candidates >= 2 THEN 'ambiguous'
            WHEN EXISTS (
              SELECT 1 FROM artifact_edge o
              JOIN artifact_edge i ON i.tenant_id = o.tenant_id AND i.project_id = o.project_id
                                  AND i.environment_id = o.environment_id
                                  AND i.step_id <> o.step_id
              WHERE o.tenant_id = v.tenant_id AND o.project_id = v.project_id
                AND o.environment_id = v.environment_id
                AND o.output_version_id = v.id AND o.input_version_id IS NULL
                AND i.input_version_id = v.id AND i.output_version_id IS NULL
            ) THEN 'plain'
            ELSE 'none' END AS match,
       CASE WHEN t.candidates = 1 THEN t.artifact_id END AS matched_artifact_id,
       CASE WHEN t.candidates = 1 THEN t.version_id END AS matched_version_id,
       CASE WHEN t.candidates = 1 THEN t.kind END AS matched_kind,
       t.candidates::int AS candidates
FROM artifact a
JOIN artifact_version v ON v.tenant_id = a.tenant_id AND v.project_id = a.project_id
                       AND v.environment_id = a.environment_id AND v.artifact_id = a.id
CROSS JOIN LATERAL (
  SELECT CASE WHEN v.version_key = 'h:' || a.artifact_ref THEN 'value_hash' ELSE 'value' END AS basis
) b
CROSS JOIN LATERAL (
  SELECT count(*) AS candidates, min(c.artifact_id) AS artifact_id, min(c.kind) AS kind,
         min(c.version_id) AS version_id
  FROM (
    SELECT c.id AS artifact_id, c.kind,
           (SELECT cv.id FROM artifact_version cv
             WHERE cv.tenant_id = c.tenant_id AND cv.project_id = c.project_id
               AND cv.environment_id = c.environment_id AND cv.artifact_id = c.id
               AND cv.version_key = '') AS version_id
    FROM artifact c
    WHERE b.basis = 'value' AND c.tenant_id = a.tenant_id AND c.project_id = a.project_id
      AND c.environment_id = a.environment_id AND c.artifact_ref = a.artifact_ref AND c.kind <> ''
    UNION ALL
    SELECT c.id, c.kind, (array_agg(cv.id ORDER BY cv.version_key COLLATE "C"))[1]
    FROM artifact_version cv
    JOIN artifact c ON c.tenant_id = cv.tenant_id AND c.project_id = cv.project_id
                   AND c.environment_id = cv.environment_id AND c.id = cv.artifact_id
                   AND c.kind <> ''
    WHERE b.basis = 'value_hash' AND cv.tenant_id = a.tenant_id AND cv.project_id = a.project_id
      AND cv.environment_id = a.environment_id AND cv.hash = a.artifact_ref
    GROUP BY c.id, c.kind
  ) c
) t
WHERE a.kind = '';
--> statement-breakpoint
-- A chunk live in two namespaces at once with two different hashes (rule 12). Pairs of rows of
-- `artifact_version_live` of one artifact: namespaces apart, both hashes known, in the same hash format
-- (a plain sha256 or the same `k:<key id>:` scheme; the formats of 0042 are never the same version) and
-- different, with intervals that overlap. A pair comes out once (`namespace_a < namespace_b`).
CREATE OR REPLACE VIEW "artifact_collision" WITH (security_invoker = on) AS
SELECT a.tenant_id, a.project_id, a.environment_id, a.artifact_id,
       a.artifact_version_id AS version_a, a.namespace AS namespace_a,
       b.artifact_version_id AS version_b, b.namespace AS namespace_b,
       greatest(a.valid_from, b.valid_from) AS overlap_from,
       least(a.valid_to, b.valid_to) AS overlap_to
FROM artifact_version_live a
JOIN artifact_version_live b ON b.tenant_id = a.tenant_id AND b.project_id = a.project_id
                            AND b.environment_id = a.environment_id AND b.artifact_id = a.artifact_id
                            AND b.namespace > a.namespace
WHERE a.hash IS NOT NULL AND b.hash IS NOT NULL AND a.hash <> b.hash
  AND (CASE WHEN a.hash LIKE 'k:%:%' THEN 'k:' || split_part(a.hash, ':', 2) ELSE '' END)
    = (CASE WHEN b.hash LIKE 'k:%:%' THEN 'k:' || split_part(b.hash, ':', 2) ELSE '' END)
  AND a.valid_from < coalesce(b.valid_to, 'infinity'::timestamptz)
  AND b.valid_from < coalesce(a.valid_to, 'infinity'::timestamptz);
--> statement-breakpoint
-- Contract C-1 of 7-1: the artifact (and version) a context item stands for. Time of the item `t`:
-- `coalesce(tool_call.started_at, turn.started_at)` at the 1 ms floor of 0061. A declared text hash (a
-- chunk) or version (a record) that names a known version gives it (`version`); one that names none gives
-- the artifact with no version (`artifact`): it never guesses. With no declaration, the versions live at
-- `t` (`live`; several: `ambiguous`; none: `artifact`). An item with no id and a text hash (`hash:<h>`)
-- stands for every chunk with a version of that hash (several: `ambiguous`). A `resource` or an
-- `unverifiable:` item gives no row.
CREATE OR REPLACE FUNCTION "artifact_of_item"(
  p_tenant text, p_project text, p_environment text, p_context_item_id bigint)
RETURNS TABLE (artifact_id bigint, artifact_version_id bigint, match text)
LANGUAGE sql STABLE SECURITY INVOKER AS $item$
WITH i AS (
  SELECT ci.kind, ci.item_ref, ci.identified, ci.text_hash,
         nullif(ci.declared_c1 ->> 'ctxflow.source_version', '') AS declared_version,
         date_trunc('milliseconds', coalesce(tc.started_at, t.started_at)) + interval '999 microseconds' AS t_q
  FROM context_item ci
  JOIN tool_call tc ON tc.tenant_id = ci.tenant_id AND tc.project_id = ci.project_id
                   AND tc.environment_id = ci.environment_id AND tc.id = ci.tool_call_id
  LEFT JOIN turn t ON t.tenant_id = tc.tenant_id AND t.project_id = tc.project_id
                  AND t.environment_id = tc.environment_id AND t.id = tc.turn_id
  WHERE ci.tenant_id = p_tenant AND ci.project_id = p_project AND ci.environment_id = p_environment
    AND ci.id = p_context_item_id
    AND ci.kind IN ('chunk', 'record') AND ci.item_ref NOT LIKE 'unverifiable:%'
), cand AS (
  SELECT a.id AS artifact_id, i.kind, a.artifact_ref, i.text_hash, i.declared_version, i.t_q
  FROM i
  JOIN artifact a ON a.tenant_id = p_tenant AND a.project_id = p_project
                 AND a.environment_id = p_environment AND a.kind = i.kind AND a.artifact_ref = i.item_ref
  WHERE i.identified
  UNION
  SELECT a.id, i.kind, a.artifact_ref, i.text_hash, i.declared_version, i.t_q
  FROM i
  JOIN artifact_version v ON v.tenant_id = p_tenant AND v.project_id = p_project
                         AND v.environment_id = p_environment AND v.hash = i.text_hash
  JOIN artifact a ON a.tenant_id = v.tenant_id AND a.project_id = v.project_id
                 AND a.environment_id = v.environment_id AND a.id = v.artifact_id AND a.kind = 'chunk'
  WHERE i.kind = 'chunk' AND NOT i.identified AND i.text_hash IS NOT NULL
), found AS (
  SELECT c.artifact_id,
         (c.kind = 'chunk' AND c.text_hash IS NOT NULL)
           OR (c.kind = 'record' AND c.declared_version IS NOT NULL) AS declared,
         (SELECT count(*) FROM cand) AS candidates,
         CASE WHEN (c.kind = 'chunk' AND c.text_hash IS NOT NULL)
                    OR (c.kind = 'record' AND c.declared_version IS NOT NULL)
              THEN ARRAY(SELECT v.id FROM artifact_version v
                         WHERE v.tenant_id = p_tenant AND v.project_id = p_project
                           AND v.environment_id = p_environment AND v.artifact_id = c.artifact_id
                           AND ((c.kind = 'chunk' AND v.hash = c.text_hash)
                                OR (c.kind = 'record' AND v.version_key = 'v:' || c.declared_version))
                         ORDER BY v.id)
              ELSE ARRAY(SELECT DISTINCT l.artifact_version_id FROM artifact_version_live l
                         WHERE l.tenant_id = p_tenant AND l.project_id = p_project
                           AND l.environment_id = p_environment AND l.artifact_id = c.artifact_id
                           -- kind and ref are the partition of the view: they let the planner read this artifact only
                           AND l.kind = c.kind AND l.artifact_ref = c.artifact_ref
                           AND l.valid_from <= c.t_q AND (l.valid_to IS NULL OR l.valid_to > c.t_q)
                         ORDER BY 1)
         END AS versions
  FROM cand c
)
SELECT f.artifact_id, v.version_id,
       CASE WHEN f.candidates > 1 OR cardinality(f.versions) > 1 THEN 'ambiguous'
            WHEN cardinality(f.versions) = 0 THEN 'artifact'
            WHEN f.declared THEN 'version'
            ELSE 'live' END
FROM found f
LEFT JOIN LATERAL unnest(f.versions) AS v(version_id) ON true
$item$;
--> statement-breakpoint
-- The items that received these artifacts (the last hop of the forward walk): candidates by id
-- (`item_ref`, items that carry one) or by text hash, then the C-1 resolution of each candidate, kept when
-- it names one of the artifacts. Newest first, at most `p_limit`.
CREATE OR REPLACE FUNCTION "artifact_consumers"(
  p_tenant text, p_project text, p_environment text, p_artifact_ids bigint[], p_limit integer)
RETURNS TABLE (
  context_item_id bigint, turn_id bigint, tool_call_id bigint, artifact_id bigint,
  artifact_version_id bigint, match text, t timestamptz)
LANGUAGE sql STABLE SECURITY INVOKER AS $consumers$
WITH arts AS (
  SELECT a.id, a.kind, a.artifact_ref FROM artifact a
  WHERE a.tenant_id = p_tenant AND a.project_id = p_project AND a.environment_id = p_environment
    AND a.id = ANY (p_artifact_ids) AND a.kind IN ('chunk', 'record')
), cand AS (
  SELECT ci.id
  FROM arts
  JOIN context_item ci ON ci.tenant_id = p_tenant AND ci.project_id = p_project
                      AND ci.environment_id = p_environment AND ci.identified
                      AND ci.item_ref = arts.artifact_ref AND ci.kind = arts.kind
  UNION
  SELECT ci.id
  FROM arts
  JOIN artifact_version v ON v.tenant_id = p_tenant AND v.project_id = p_project
                         AND v.environment_id = p_environment AND v.artifact_id = arts.id
                         AND v.hash IS NOT NULL
  JOIN context_item ci ON ci.tenant_id = p_tenant AND ci.project_id = p_project
                      AND ci.environment_id = p_environment AND ci.text_hash = v.hash
  WHERE arts.kind = 'chunk'
)
SELECT ci.id, tc.turn_id, tc.id, m.artifact_id, m.artifact_version_id, m.match,
       coalesce(tc.started_at, t.started_at)
FROM cand
JOIN context_item ci ON ci.tenant_id = p_tenant AND ci.project_id = p_project
                    AND ci.environment_id = p_environment AND ci.id = cand.id
JOIN tool_call tc ON tc.tenant_id = ci.tenant_id AND tc.project_id = ci.project_id
                 AND tc.environment_id = ci.environment_id AND tc.id = ci.tool_call_id
LEFT JOIN turn t ON t.tenant_id = tc.tenant_id AND t.project_id = tc.project_id
                AND t.environment_id = tc.environment_id AND t.id = tc.turn_id
CROSS JOIN LATERAL artifact_of_item(p_tenant, p_project, p_environment, ci.id) m
WHERE m.artifact_id = ANY (p_artifact_ids)
ORDER BY coalesce(tc.started_at, t.started_at) DESC NULLS LAST, ci.id DESC
LIMIT p_limit
$consumers$;
--> statement-breakpoint
-- `artifact_edge_resolved` with the unknown version (`version_key = ''`, what a plain value that matched a
-- declared artifact resolves to) given as null: a node of unknown version matches every version of its
-- artifact (7-3 oracle 2), so the walk must not join it to the one row that holds the empty key.
CREATE OR REPLACE VIEW "artifact_edge_open" WITH (security_invoker = on) AS
SELECT r.edge_id, r.tenant_id, r.project_id, r.environment_id, r.trace_ref, r.span_ref,
       r.step_id, r.link_confidence,
       r.input_artifact_id,
       CASE WHEN iu.id IS NULL THEN r.input_version_id END AS input_version_id,
       r.input_match,
       r.output_artifact_id,
       CASE WHEN ou.id IS NULL THEN r.output_version_id END AS output_version_id,
       r.output_match
FROM artifact_edge_resolved r
LEFT JOIN artifact_version iu ON iu.tenant_id = r.tenant_id AND iu.project_id = r.project_id
                             AND iu.environment_id = r.environment_id AND iu.id = r.input_version_id
                             AND iu.version_key = ''
LEFT JOIN artifact_version ou ON ou.tenant_id = r.tenant_id AND ou.project_id = r.project_id
                             AND ou.environment_id = r.environment_id AND ou.id = r.output_version_id
                             AND ou.version_key = '';
--> statement-breakpoint
-- Bounded walk over the edges of 7-1 (rows input -> step and step -> output, plus pair rows for an
-- explicit derivation), read from `artifact_edge_open` (`artifact_edge_resolved` of 7-2b oracle 1: plain values already matched).
-- A node is an artifact version (`version_id` null: unknown version, it matches every version of the
-- artifact, 7-3 oracle 2); a step is a node reached from an output (backward) or an input (forward),
-- and its other side is the set the pairs allow: an input reaches an output when a pair names both, or
-- when the output has no pair at all (derivation from every input). One row per edge walked, no row for
-- every (input, output) of a step. One level per iteration: the chain key is in every query over the
-- base tables, a node already visited is not expanded again (the depth is no part of its identity) and
-- the walk stops after `p_max_depth` levels or when more than `p_max_hops` rows came out (the extra row
-- only tells the cut). `kind`: `input` (version -> step: `from_*`), `output` (step -> version: `to_*`) or
-- `unobserved` (version -> version, no step, only when no declared route joins the same two versions).
CREATE OR REPLACE FUNCTION "provenance_walk"(
  p_tenant text, p_project text, p_environment text, p_direction text,
  p_artifact_ids bigint[], p_version_ids bigint[], p_max_depth integer, p_max_hops integer)
RETURNS TABLE (
  depth integer, edge_id bigint, kind text, step_id bigint, trace_ref text, link_confidence text,
  from_artifact_id bigint, from_version_id bigint, from_match text,
  to_artifact_id bigint, to_version_id bigint, to_match text)
LANGUAGE plpgsql STABLE SECURITY INVOKER AS $walk$
#variable_conflict use_column
DECLARE
  d integer := 0;
  total integer := 0;
  f_a bigint[] := p_artifact_ids;
  f_v bigint[] := p_version_ids;
  n_a bigint[];
  n_v bigint[];
  visited text[] := ARRAY(SELECT s.a || ':' || coalesce(s.v, 0) FROM unnest(p_artifact_ids, p_version_ids) AS s(a, v));
  seen bigint[] := '{}';
  r record;
  nk text;
BEGIN
  -- A start on the unknown version stands for every version of its artifact.
  f_v := ARRAY(SELECT CASE WHEN EXISTS (SELECT 1 FROM artifact_version uv
                                         WHERE uv.tenant_id = p_tenant AND uv.project_id = p_project AND uv.environment_id = p_environment
                                           AND uv.id = s.v AND uv.version_key = '') THEN NULL ELSE s.v END
               FROM unnest(p_artifact_ids, p_version_ids) WITH ORDINALITY AS s(a, v, o) ORDER BY s.o);
  visited := ARRAY(SELECT s.a || ':' || coalesce(s.v, 0) FROM unnest(p_artifact_ids, f_v) AS s(a, v));
  IF p_direction NOT IN ('backward', 'forward') THEN
    RAISE EXCEPTION 'provenance_walk: direction must be backward or forward, got %', p_direction;
  END IF;
  WHILE d < p_max_depth AND cardinality(f_a) > 0 LOOP
    d := d + 1;
    n_a := '{}';
    n_v := '{}';
    IF p_direction = 'backward' THEN
      FOR r IN
        WITH fr AS (SELECT s.a, s.v FROM unnest(f_a, f_v) AS s(a, v)),
        cand_v AS MATERIALIZED (
          SELECT v.id FROM fr
          JOIN artifact_version v ON v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_environment AND v.artifact_id = fr.a AND (fr.v IS NULL OR v.id = fr.v)
          UNION
          SELECT uv.id FROM fr
          JOIN artifact_version uv ON uv.tenant_id = p_tenant AND uv.project_id = p_project AND uv.environment_id = p_environment AND uv.artifact_id = fr.a AND uv.version_key = ''
          UNION
          SELECT pv.id FROM fr
          JOIN artifact a ON a.tenant_id = p_tenant AND a.project_id = p_project AND a.environment_id = p_environment AND a.id = fr.a AND a.kind <> ''
          JOIN artifact pa ON pa.tenant_id = p_tenant AND pa.project_id = p_project AND pa.environment_id = p_environment AND pa.kind = '' AND pa.artifact_ref = a.artifact_ref
          JOIN artifact_version pv ON pv.tenant_id = p_tenant AND pv.project_id = p_project AND pv.environment_id = p_environment AND pv.artifact_id = pa.id
          UNION
          SELECT pv.id FROM fr
          JOIN artifact_version cv ON cv.tenant_id = p_tenant AND cv.project_id = p_project AND cv.environment_id = p_environment AND cv.artifact_id = fr.a AND cv.hash IS NOT NULL
          JOIN artifact pa ON pa.tenant_id = p_tenant AND pa.project_id = p_project AND pa.environment_id = p_environment AND pa.kind = '' AND pa.artifact_ref = cv.hash
          JOIN artifact_version pv ON pv.tenant_id = p_tenant AND pv.project_id = p_project AND pv.environment_id = p_environment AND pv.artifact_id = pa.id
        ), cand_e AS MATERIALIZED (
          SELECT e.id FROM artifact_edge e
          WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_environment AND e.output_version_id = ANY (ARRAY(SELECT id FROM cand_v))
            AND (e.step_id IS NULL OR e.input_version_id IS NULL)
        ), a_rows AS (
          SELECT r.edge_id, r.step_id, r.trace_ref, r.link_confidence,
                 r.output_artifact_id AS art, r.output_version_id AS ver, r.output_match AS match,
                 r.input_artifact_id AS in_art, r.input_version_id AS in_ver, r.input_match AS in_match,
                 r.output_artifact_id AS out_art, r.output_version_id AS out_ver, r.output_match AS out_match,
                 e.output_version_id AS raw, e.input_version_id AS raw_in, e.output_version_id AS raw_out
          FROM artifact_edge_open r
          JOIN artifact_edge e ON e.id = r.edge_id AND e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_environment
          WHERE r.tenant_id = p_tenant AND r.project_id = p_project AND r.environment_id = p_environment AND r.edge_id = ANY (ARRAY(SELECT id FROM cand_e))
            AND NOT (r.edge_id = ANY (seen))
            AND r.output_match IS DISTINCT FROM 'none' AND r.input_match IS DISTINCT FROM 'none'
            AND r.output_artifact_id IS NOT NULL
            AND EXISTS (SELECT 1 FROM fr WHERE fr.a = r.output_artifact_id
                          AND (fr.v IS NULL OR r.output_version_id IS NULL OR fr.v = r.output_version_id))
        ), far_c AS MATERIALIZED (
          SELECT DISTINCT ef.id
          FROM (SELECT DISTINCT x.step_id, x.raw FROM a_rows x WHERE x.step_id IS NOT NULL) a
          JOIN artifact_edge ef ON ef.tenant_id = p_tenant AND ef.project_id = p_project AND ef.environment_id = p_environment AND ef.step_id = a.step_id
                               AND ef.output_version_id IS NULL AND ef.input_version_id IS NOT NULL
          WHERE EXISTS (SELECT 1 FROM artifact_edge p
                        WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = a.step_id
                          AND p.input_version_id = ef.input_version_id AND p.output_version_id = a.raw)
             OR NOT EXISTS (SELECT 1 FROM artifact_edge p
                            WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = a.step_id
                              AND p.output_version_id = a.raw AND p.input_version_id IS NOT NULL)
        ), f_rows AS (
          SELECT r.edge_id, r.step_id, r.trace_ref, r.link_confidence,
                 r.input_artifact_id AS art, r.input_version_id AS ver, r.input_match AS match
          FROM artifact_edge_open r
          WHERE r.tenant_id = p_tenant AND r.project_id = p_project AND r.environment_id = p_environment AND r.edge_id = ANY (ARRAY(SELECT id FROM far_c))
            AND NOT (r.edge_id = ANY (seen))
            AND r.input_match IS DISTINCT FROM 'none' AND r.input_artifact_id IS NOT NULL
        )
        SELECT 'output'::text AS kind, a.edge_id, a.step_id, a.trace_ref, a.link_confidence,
               NULL::bigint AS from_a, NULL::bigint AS from_v, NULL::text AS from_m, a.art AS to_a, a.ver AS to_v, a.match AS to_m
        FROM a_rows a WHERE a.step_id IS NOT NULL
        UNION ALL
        SELECT 'input', f.edge_id, f.step_id, f.trace_ref, f.link_confidence,
               f.art, f.ver, f.match, NULL, NULL, NULL
        FROM f_rows f
        UNION ALL
        SELECT 'unobserved', a.edge_id, NULL, a.trace_ref, 'unobserved',
               a.in_art, a.in_ver, a.in_match, a.out_art, a.out_ver, a.out_match
        FROM a_rows a
        WHERE a.step_id IS NULL
          AND NOT EXISTS (
            SELECT 1 FROM artifact_edge si
            JOIN artifact_edge so ON so.tenant_id = si.tenant_id AND so.project_id = si.project_id
                                 AND so.environment_id = si.environment_id AND so.step_id = si.step_id
            WHERE si.tenant_id = p_tenant AND si.project_id = p_project AND si.environment_id = p_environment AND si.input_version_id = a.raw_in AND si.output_version_id IS NULL
              AND so.output_version_id = a.raw_out AND so.input_version_id IS NULL
              AND (EXISTS (SELECT 1 FROM artifact_edge p
                           WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = si.step_id
                             AND p.input_version_id = si.input_version_id
                             AND p.output_version_id = so.output_version_id)
                   OR NOT EXISTS (SELECT 1 FROM artifact_edge p
                                  WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = si.step_id
                                    AND p.output_version_id = so.output_version_id
                                    AND p.input_version_id IS NOT NULL)))
        ORDER BY 1, 2
      LOOP
        depth := d; edge_id := r.edge_id; kind := r.kind; step_id := r.step_id; trace_ref := r.trace_ref;
        link_confidence := r.link_confidence;
        from_artifact_id := r.from_a; from_version_id := r.from_v; from_match := r.from_m;
        to_artifact_id := r.to_a; to_version_id := r.to_v; to_match := r.to_m;
        RETURN NEXT;
        seen := seen || r.edge_id;
        total := total + 1;
        IF total > p_max_hops THEN RETURN; END IF;
        IF r.from_a IS NOT NULL THEN
          nk := r.from_a || ':' || coalesce(r.from_v, 0);
          IF NOT (nk = ANY (visited)) AND NOT ((r.from_a || ':0') = ANY (visited)) THEN
            visited := visited || nk;
            n_a := n_a || r.from_a;
            n_v := n_v || r.from_v;
          END IF;
        END IF;
      END LOOP;
    ELSE
      FOR r IN
        WITH fr AS (SELECT s.a, s.v FROM unnest(f_a, f_v) AS s(a, v)),
        cand_v AS MATERIALIZED (
          SELECT v.id FROM fr
          JOIN artifact_version v ON v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_environment AND v.artifact_id = fr.a AND (fr.v IS NULL OR v.id = fr.v)
          UNION
          SELECT uv.id FROM fr
          JOIN artifact_version uv ON uv.tenant_id = p_tenant AND uv.project_id = p_project AND uv.environment_id = p_environment AND uv.artifact_id = fr.a AND uv.version_key = ''
          UNION
          SELECT pv.id FROM fr
          JOIN artifact a ON a.tenant_id = p_tenant AND a.project_id = p_project AND a.environment_id = p_environment AND a.id = fr.a AND a.kind <> ''
          JOIN artifact pa ON pa.tenant_id = p_tenant AND pa.project_id = p_project AND pa.environment_id = p_environment AND pa.kind = '' AND pa.artifact_ref = a.artifact_ref
          JOIN artifact_version pv ON pv.tenant_id = p_tenant AND pv.project_id = p_project AND pv.environment_id = p_environment AND pv.artifact_id = pa.id
          UNION
          SELECT pv.id FROM fr
          JOIN artifact_version cv ON cv.tenant_id = p_tenant AND cv.project_id = p_project AND cv.environment_id = p_environment AND cv.artifact_id = fr.a AND cv.hash IS NOT NULL
          JOIN artifact pa ON pa.tenant_id = p_tenant AND pa.project_id = p_project AND pa.environment_id = p_environment AND pa.kind = '' AND pa.artifact_ref = cv.hash
          JOIN artifact_version pv ON pv.tenant_id = p_tenant AND pv.project_id = p_project AND pv.environment_id = p_environment AND pv.artifact_id = pa.id
        ), cand_e AS MATERIALIZED (
          SELECT e.id FROM artifact_edge e
          WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_environment AND e.input_version_id = ANY (ARRAY(SELECT id FROM cand_v))
            AND (e.step_id IS NULL OR e.output_version_id IS NULL)
        ), a_rows AS (
          SELECT r.edge_id, r.step_id, r.trace_ref, r.link_confidence,
                 r.input_artifact_id AS art, r.input_version_id AS ver, r.input_match AS match,
                 r.input_artifact_id AS in_art, r.input_version_id AS in_ver, r.input_match AS in_match,
                 r.output_artifact_id AS out_art, r.output_version_id AS out_ver, r.output_match AS out_match,
                 e.input_version_id AS raw, e.input_version_id AS raw_in, e.output_version_id AS raw_out
          FROM artifact_edge_open r
          JOIN artifact_edge e ON e.id = r.edge_id AND e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_environment
          WHERE r.tenant_id = p_tenant AND r.project_id = p_project AND r.environment_id = p_environment AND r.edge_id = ANY (ARRAY(SELECT id FROM cand_e))
            AND NOT (r.edge_id = ANY (seen))
            AND r.input_match IS DISTINCT FROM 'none' AND r.output_match IS DISTINCT FROM 'none'
            AND r.input_artifact_id IS NOT NULL
            AND EXISTS (SELECT 1 FROM fr WHERE fr.a = r.input_artifact_id
                          AND (fr.v IS NULL OR r.input_version_id IS NULL OR fr.v = r.input_version_id))
        ), far_c AS MATERIALIZED (
          SELECT DISTINCT ef.id
          FROM (SELECT DISTINCT x.step_id, x.raw FROM a_rows x WHERE x.step_id IS NOT NULL) a
          JOIN artifact_edge ef ON ef.tenant_id = p_tenant AND ef.project_id = p_project AND ef.environment_id = p_environment AND ef.step_id = a.step_id
                               AND ef.input_version_id IS NULL AND ef.output_version_id IS NOT NULL
          WHERE EXISTS (SELECT 1 FROM artifact_edge p
                        WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = a.step_id
                          AND p.input_version_id = a.raw AND p.output_version_id = ef.output_version_id)
             OR NOT EXISTS (SELECT 1 FROM artifact_edge p
                            WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = a.step_id
                              AND p.output_version_id = ef.output_version_id AND p.input_version_id IS NOT NULL)
        ), f_rows AS (
          SELECT r.edge_id, r.step_id, r.trace_ref, r.link_confidence,
                 r.output_artifact_id AS art, r.output_version_id AS ver, r.output_match AS match
          FROM artifact_edge_open r
          WHERE r.tenant_id = p_tenant AND r.project_id = p_project AND r.environment_id = p_environment AND r.edge_id = ANY (ARRAY(SELECT id FROM far_c))
            AND NOT (r.edge_id = ANY (seen))
            AND r.output_match IS DISTINCT FROM 'none' AND r.output_artifact_id IS NOT NULL
        )
        SELECT 'input'::text AS kind, a.edge_id, a.step_id, a.trace_ref, a.link_confidence,
               a.art AS from_a, a.ver AS from_v, a.match AS from_m, NULL::bigint AS to_a, NULL::bigint AS to_v, NULL::text AS to_m
        FROM a_rows a WHERE a.step_id IS NOT NULL
        UNION ALL
        SELECT 'output', f.edge_id, f.step_id, f.trace_ref, f.link_confidence,
               NULL, NULL, NULL, f.art, f.ver, f.match
        FROM f_rows f
        UNION ALL
        SELECT 'unobserved', a.edge_id, NULL, a.trace_ref, 'unobserved',
               a.in_art, a.in_ver, a.in_match, a.out_art, a.out_ver, a.out_match
        FROM a_rows a
        WHERE a.step_id IS NULL
          AND NOT EXISTS (
            SELECT 1 FROM artifact_edge si
            JOIN artifact_edge so ON so.tenant_id = si.tenant_id AND so.project_id = si.project_id
                                 AND so.environment_id = si.environment_id AND so.step_id = si.step_id
            WHERE si.tenant_id = p_tenant AND si.project_id = p_project AND si.environment_id = p_environment AND si.input_version_id = a.raw_in AND si.output_version_id IS NULL
              AND so.output_version_id = a.raw_out AND so.input_version_id IS NULL
              AND (EXISTS (SELECT 1 FROM artifact_edge p
                           WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = si.step_id
                             AND p.input_version_id = si.input_version_id
                             AND p.output_version_id = so.output_version_id)
                   OR NOT EXISTS (SELECT 1 FROM artifact_edge p
                                  WHERE p.tenant_id = p_tenant AND p.project_id = p_project AND p.environment_id = p_environment AND p.step_id = si.step_id
                                    AND p.output_version_id = so.output_version_id
                                    AND p.input_version_id IS NOT NULL)))
        ORDER BY 1, 2
      LOOP
        depth := d; edge_id := r.edge_id; kind := r.kind; step_id := r.step_id; trace_ref := r.trace_ref;
        link_confidence := r.link_confidence;
        from_artifact_id := r.from_a; from_version_id := r.from_v; from_match := r.from_m;
        to_artifact_id := r.to_a; to_version_id := r.to_v; to_match := r.to_m;
        RETURN NEXT;
        seen := seen || r.edge_id;
        total := total + 1;
        IF total > p_max_hops THEN RETURN; END IF;
        IF r.to_a IS NOT NULL THEN
          nk := r.to_a || ':' || coalesce(r.to_v, 0);
          IF NOT (nk = ANY (visited)) AND NOT ((r.to_a || ':0') = ANY (visited)) THEN
            visited := visited || nk;
            n_a := n_a || r.to_a;
            n_v := n_v || r.to_v;
          END IF;
        END IF;
      END LOOP;
    END IF;
    f_a := n_a;
    f_v := n_v;
  END LOOP;
END
$walk$;
--> statement-breakpoint
-- Runs of the environment for the list of Pipelines: the declared ones (a `pipeline` row, `run_ref` =
-- `pipeline.ref`) and the runs of a trace (7-3 oracle 1: a trace with at least one step and no step with a
-- pipeline; `run_ref` = the trace id, 32 hex characters against the 22 of a ref). A failed step counts
-- unless a later attempt took over (`step_superseded`). `parent_ref` is the `ref` of the parent run when it
-- exists in this chain key.
CREATE OR REPLACE VIEW "pipeline_run_list" WITH (security_invoker = on) AS
SELECT p.tenant_id, p.project_id, p.environment_id, p.ref AS run_ref, 'declared'::text AS kind,
       p.id AS pipeline_id, NULL::text AS trace_ref, p.name,
       pp.ref AS parent_ref, pp.name AS parent_name,
       min(s.started_at) AS started_at, max(s.ended_at) AS ended_at,
       bool_or(s.ended_at IS NULL) AS open,
       CASE WHEN count(*) FILTER (WHERE s.status = 'failed' AND sup.step_id IS NULL) > 0
            THEN 'failed' ELSE 'ok' END AS status,
       count(*) AS step_count,
       count(*) FILTER (WHERE s.status = 'failed' AND sup.step_id IS NULL) AS failed_steps,
       count(DISTINCT s.trace_ref) AS trace_count
FROM pipeline p
JOIN step s ON s.tenant_id = p.tenant_id AND s.project_id = p.project_id
           AND s.environment_id = p.environment_id AND s.pipeline_id = p.id
LEFT JOIN step_superseded sup ON sup.tenant_id = s.tenant_id AND sup.project_id = s.project_id
                             AND sup.environment_id = s.environment_id AND sup.step_id = s.id
LEFT JOIN pipeline pp ON pp.tenant_id = p.tenant_id AND pp.project_id = p.project_id
                     AND pp.environment_id = p.environment_id AND pp.pipeline_ref = p.parent_ref
GROUP BY p.tenant_id, p.project_id, p.environment_id, p.id, pp.id
UNION ALL
SELECT s.tenant_id, s.project_id, s.environment_id, s.trace_ref, 'trace',
       NULL, s.trace_ref, NULL, NULL, NULL,
       min(s.started_at), max(s.ended_at), bool_or(s.ended_at IS NULL),
       CASE WHEN bool_or(s.status = 'failed') THEN 'failed' ELSE 'ok' END,
       count(*), count(*) FILTER (WHERE s.status = 'failed'), 1
FROM step s
WHERE s.pipeline_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM step x
                  WHERE x.tenant_id = s.tenant_id AND x.project_id = s.project_id
                    AND x.environment_id = s.environment_id AND x.trace_ref = s.trace_ref
                    AND x.pipeline_id IS NOT NULL)
GROUP BY s.tenant_id, s.project_id, s.environment_id, s.trace_ref;
--> statement-breakpoint
REVOKE ALL ON "artifact_collision", "pipeline_run_list", "artifact_edge_open" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "artifact_collision", "pipeline_run_list", "artifact_edge_open" TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "artifact_of_item"(text, text, text, bigint) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "artifact_of_item"(text, text, text, bigint) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "artifact_consumers"(text, text, text, bigint[], integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "artifact_consumers"(text, text, text, bigint[], integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION "provenance_walk"(text, text, text, text, bigint[], bigint[], integer, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION "provenance_walk"(text, text, text, text, bigint[], bigint[], integer, integer) TO ctxflow_app;
--> statement-breakpoint
DO $$
DECLARE
  v text;
  f text;
BEGIN
  FOREACH v IN ARRAY ARRAY['artifact_collision', 'pipeline_run_list', 'artifact_edge_open'] LOOP
    IF NOT EXISTS (
      SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
      WHERE n.nspname = 'public' AND c.relname = v AND c.relkind = 'v'
        AND 'security_invoker=on' = ANY (c.reloptions)) THEN
      RAISE EXCEPTION '%: view without security_invoker', v;
    END IF;
    IF NOT has_table_privilege('ctxflow_app', 'public.' || v, 'SELECT')
       OR has_table_privilege('ctxflow_app', 'public.' || v, 'INSERT')
       OR has_table_privilege('ctxflow_app', 'public.' || v, 'UPDATE')
       OR has_table_privilege('ctxflow_app', 'public.' || v, 'DELETE') THEN
      RAISE EXCEPTION '%: the view must be SELECT-only for ctxflow_app', v;
    END IF;
  END LOOP;
  FOREACH f IN ARRAY ARRAY['artifact_of_item', 'artifact_consumers', 'provenance_walk'] LOOP
    IF EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
               WHERE n.nspname = 'public' AND p.proname = f AND p.prosecdef) THEN
      RAISE EXCEPTION '%: must be SECURITY INVOKER', f;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
                   WHERE n.nspname = 'public' AND p.proname = f
                     AND has_function_privilege('ctxflow_app', p.oid, 'EXECUTE')) THEN
      RAISE EXCEPTION '%: ctxflow_app cannot execute it', f;
    END IF;
  END LOOP;
END $$;
