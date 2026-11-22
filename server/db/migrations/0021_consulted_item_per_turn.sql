-- Consulted catalog, review fixes (M07 T8). Replaces the view of 0020 (not merged yet elsewhere):
-- * one row per (turn, item_ref, source): a chunk retrieved twice in a turn (search + rerank, or a
--   repeated search) counts once, so `retrieved` = distinct (turn, item) pairs;
-- * `used` and `assessed` are 0/1 per row and only for the scoring method `lexical-overlap-v1`
--   (any assessment of that method that says used), so used <= assessed <= retrieved always holds.
-- security_invoker = on: the caller's privileges and RLS apply to every table behind the view.
DROP VIEW "consulted_item";
--> statement-breakpoint
-- Lets the catalog find the items of one document without scanning the project. The hash is a
-- STORED generated column on purpose: (1) md5 keeps the index entry small whatever the length of
-- a source id (a btree row is limited to ~2.7 kB and ingestion does not bound `declared_c1`);
-- (2) under RLS a clause is an index condition only if it has no non-leakproof function, and
-- md5() and jsonb ->> are not leakproof, so an expression index would never be used. The unknown
-- source is md5('').
ALTER TABLE "context_item" ADD COLUMN "source_md5" text
  GENERATED ALWAYS AS (md5(coalesce(nullif("declared_c1" ->> 'ctxflow.source_id', ''), ''))) STORED NOT NULL;
--> statement-breakpoint
CREATE INDEX "context_item_source_md5_idx" ON "context_item" USING btree ("tenant_id", "project_id", "source_md5");
--> statement-breakpoint
CREATE VIEW "consulted_item" WITH (security_invoker = on) AS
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
) x
CROSS JOIN LATERAL (
  SELECT
    (count(*) > 0)::int AS assessed,
    coalesce(bool_or(ua.used)::int, 0) AS used
  FROM "usage_assessment" ua
  WHERE ua.turn_id = x.turn_id
    AND ua.item_ref = x.item_ref
    AND ua.scoring_method = 'lexical-overlap-v1'
) u
WHERE x.rn = 1;
