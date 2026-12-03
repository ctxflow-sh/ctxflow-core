CREATE TABLE "pipeline" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "pipeline_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"pipeline_ref" text NOT NULL,
	"name" text,
	"parent_ref" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	CONSTRAINT "pipeline_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
ALTER TABLE "call_operation" ADD COLUMN "step_span_ref" text;--> statement-breakpoint
ALTER TABLE "turn" ADD COLUMN "step_span_ref" text;--> statement-breakpoint
ALTER TABLE "step" ADD COLUMN "pipeline_id" bigint;--> statement-breakpoint
ALTER TABLE "step" ADD COLUMN "parent_span_ref" text;--> statement-breakpoint
ALTER TABLE "pipeline" ADD CONSTRAINT "pipeline_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "pipeline_key_uq" ON "pipeline" USING btree ("tenant_id","project_id","environment_id","pipeline_ref");--> statement-breakpoint
ALTER TABLE "step" ADD CONSTRAINT "step_pipeline_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","pipeline_id") REFERENCES "public"."pipeline"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "artifact_ref_idx" ON "artifact" USING btree ("tenant_id","project_id","environment_id","artifact_ref");--> statement-breakpoint
CREATE INDEX "step_pipeline_idx" ON "step" USING btree ("pipeline_id") WHERE "step"."pipeline_id" is not null;
--> statement-breakpoint
-- Row level security of `pipeline` (pattern of 0054 and 0062).
--> statement-breakpoint
ALTER TABLE "pipeline" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "pipeline" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "pipeline"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                 WHERE n.nspname = 'public' AND c.relname = 'pipeline'
                   AND c.relrowsecurity AND c.relforcerowsecurity) THEN
    RAISE EXCEPTION 'pipeline: row level security is not enforced';
  END IF;
  IF NOT (has_table_privilege('ctxflow_app', 'public.pipeline', 'SELECT')
          AND has_table_privilege('ctxflow_app', 'public.pipeline', 'INSERT')
          AND has_table_privilege('ctxflow_app', 'public.pipeline', 'UPDATE')
          AND has_table_privilege('ctxflow_app', 'public.pipeline', 'DELETE')) THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on pipeline';
  END IF;
END
$$;
--> statement-breakpoint
-- Failed steps a later attempt took over (7-2b oracle 4, 10). The identity of a step is
-- (pipeline, name, sorted set of input versions); it is superseded when another step of the same
-- identity has a greater `attempt`, or both have none and the other started later. A function of
-- the rows only, so an incremental run and a rebuild agree (P6). Joins use the full chain key.
CREATE OR REPLACE VIEW "step_superseded" WITH (security_invoker = on) AS
WITH step_inputs AS (
  SELECT s.tenant_id, s.project_id, s.environment_id, s.id AS step_id, s.pipeline_id, s.name,
         s.status, s.attempt, s.started_at,
         coalesce(array_agg(DISTINCT e.input_version_id ORDER BY e.input_version_id)
                  FILTER (WHERE e.input_version_id IS NOT NULL), '{}'::bigint[]) AS inputs
  FROM step s
  LEFT JOIN artifact_edge e ON e.tenant_id = s.tenant_id AND e.project_id = s.project_id
                           AND e.environment_id = s.environment_id AND e.step_id = s.id
  WHERE s.pipeline_id IS NOT NULL
  GROUP BY s.tenant_id, s.project_id, s.environment_id, s.id
)
SELECT a.tenant_id, a.project_id, a.environment_id, a.step_id
FROM step_inputs a
WHERE a.status = 'failed'
  AND EXISTS (
    SELECT 1 FROM step_inputs b
    WHERE b.tenant_id = a.tenant_id AND b.project_id = a.project_id
      AND b.environment_id = a.environment_id AND b.pipeline_id = a.pipeline_id
      AND b.name = a.name AND b.inputs = a.inputs AND b.step_id <> a.step_id
      AND ((a.attempt IS NOT NULL AND b.attempt > a.attempt)
           OR (a.attempt IS NULL AND b.attempt IS NULL AND b.started_at > a.started_at)));
--> statement-breakpoint
-- One row per pipeline run: times from its steps, `failed` when a step failed and no later attempt
-- took over (`step_superseded`). `parent_pipeline_id` resolves `parent_ref` inside the chain key.
CREATE OR REPLACE VIEW "pipeline_run" WITH (security_invoker = on) AS
SELECT p.tenant_id, p.project_id, p.environment_id, p.id AS pipeline_id, p.pipeline_ref, p.name,
       p.parent_ref, pp.id AS parent_pipeline_id,
       min(s.started_at) AS started_at, max(s.ended_at) AS ended_at,
       bool_or(s.ended_at IS NULL) AS open,
       CASE WHEN bool_or(s.status = 'failed' AND sup.step_id IS NULL) THEN 'failed' ELSE 'ok' END AS status,
       count(s.id) AS step_count, count(DISTINCT s.trace_ref) AS trace_count
FROM pipeline p
JOIN step s ON s.tenant_id = p.tenant_id AND s.project_id = p.project_id
           AND s.environment_id = p.environment_id AND s.pipeline_id = p.id
LEFT JOIN step_superseded sup ON sup.tenant_id = s.tenant_id AND sup.project_id = s.project_id
                             AND sup.environment_id = s.environment_id AND sup.step_id = s.id
LEFT JOIN pipeline pp ON pp.tenant_id = p.tenant_id AND pp.project_id = p.project_id
                     AND pp.environment_id = p.environment_id AND pp.pipeline_ref = p.parent_ref
GROUP BY p.tenant_id, p.project_id, p.environment_id, p.id, pp.id;
--> statement-breakpoint
-- Read-time match of the plain values (artifacts of kind '') against the declared ones (7-2b
-- oracle 1), by the full chain key. A plain version is `value` (unknown version, id = the value) or
-- `value_hash` (version `h:<id>`, id = sha256). `match`: `kind` (one artifact, `matched_kind`),
-- `ambiguous` (several, no target), `plain` (no artifact, but one step outputs it and another takes
-- it: the plain artifact joins them) or `none`. A `value` match has the unknown version of the
-- artifact (null when no step named it); only `value_hash` gives a version.
CREATE OR REPLACE VIEW "artifact_plain_match" WITH (security_invoker = on) AS
WITH plain AS (
  SELECT v.tenant_id, v.project_id, v.environment_id, a.id AS artifact_id, v.id AS version_id,
         a.artifact_ref,
         CASE WHEN v.version_key = 'h:' || a.artifact_ref THEN 'value_hash' ELSE 'value' END AS basis
  FROM artifact a
  JOIN artifact_version v ON v.tenant_id = a.tenant_id AND v.project_id = a.project_id
                         AND v.environment_id = a.environment_id AND v.artifact_id = a.id
  WHERE a.kind = ''
), candidates AS (
  SELECT p.version_id AS plain_version_id, c.id AS artifact_id, c.kind,
         (SELECT cv.id FROM artifact_version cv
           WHERE cv.tenant_id = c.tenant_id AND cv.project_id = c.project_id
             AND cv.environment_id = c.environment_id AND cv.artifact_id = c.id
             AND cv.version_key = '') AS version_id
  FROM plain p
  JOIN artifact c ON c.tenant_id = p.tenant_id AND c.project_id = p.project_id
                 AND c.environment_id = p.environment_id AND c.artifact_ref = p.artifact_ref
                 AND c.kind <> ''
  WHERE p.basis = 'value'
  UNION ALL
  SELECT p.version_id, c.id, c.kind,
         (array_agg(cv.id ORDER BY cv.version_key COLLATE "C"))[1]
  FROM plain p
  JOIN artifact_version cv ON cv.tenant_id = p.tenant_id AND cv.project_id = p.project_id
                          AND cv.environment_id = p.environment_id AND cv.hash = p.artifact_ref
  JOIN artifact c ON c.tenant_id = cv.tenant_id AND c.project_id = cv.project_id
                 AND c.environment_id = cv.environment_id AND c.id = cv.artifact_id
                 AND c.kind <> ''
  WHERE p.basis = 'value_hash'
  GROUP BY p.version_id, c.id, c.kind
), tally AS (
  SELECT plain_version_id, count(*) AS candidates, min(artifact_id) AS artifact_id,
         min(kind) AS kind, min(version_id) AS version_id
  FROM candidates
  GROUP BY plain_version_id
)
SELECT p.tenant_id, p.project_id, p.environment_id, p.artifact_id AS plain_artifact_id,
       p.version_id AS plain_version_id, p.artifact_ref, p.basis,
       CASE WHEN coalesce(t.candidates, 0) = 1 THEN 'kind'
            WHEN coalesce(t.candidates, 0) >= 2 THEN 'ambiguous'
            WHEN EXISTS (
              SELECT 1 FROM artifact_edge o
              JOIN artifact_edge i ON i.tenant_id = o.tenant_id AND i.project_id = o.project_id
                                  AND i.environment_id = o.environment_id
                                  AND i.step_id <> o.step_id
              WHERE o.tenant_id = p.tenant_id AND o.project_id = p.project_id
                AND o.environment_id = p.environment_id
                AND o.output_version_id = p.version_id AND o.input_version_id IS NULL
                AND i.input_version_id = p.version_id AND i.output_version_id IS NULL
            ) THEN 'plain'
            ELSE 'none' END AS match,
       CASE WHEN coalesce(t.candidates, 0) = 1 THEN t.artifact_id END AS matched_artifact_id,
       CASE WHEN coalesce(t.candidates, 0) = 1 THEN t.version_id END AS matched_version_id,
       CASE WHEN coalesce(t.candidates, 0) = 1 THEN t.kind END AS matched_kind,
       coalesce(t.candidates, 0)::int AS candidates
FROM plain p
LEFT JOIN tally t ON t.plain_version_id = p.version_id;
--> statement-breakpoint
-- The edge with the plain ends replaced by what they match (7-2b oracle 1): the single read surface
-- of 7-3, which never reads `artifact_edge` directly for plain values. A `kind` match gives the
-- matched artifact (and its version, null when unknown); `plain`, `ambiguous` and `none` keep the
-- plain end and say their `match`. `*_match` is null for an end that is not a plain value.
CREATE OR REPLACE VIEW "artifact_edge_resolved" WITH (security_invoker = on) AS
SELECT e.id AS edge_id, e.tenant_id, e.project_id, e.environment_id, e.trace_ref, e.span_ref,
       e.step_id, e.link_confidence,
       CASE WHEN im.match = 'kind' THEN im.matched_artifact_id ELSE iv.artifact_id END AS input_artifact_id,
       CASE WHEN im.match = 'kind' THEN im.matched_version_id ELSE e.input_version_id END AS input_version_id,
       im.match AS input_match,
       CASE WHEN om.match = 'kind' THEN om.matched_artifact_id ELSE ov.artifact_id END AS output_artifact_id,
       CASE WHEN om.match = 'kind' THEN om.matched_version_id ELSE e.output_version_id END AS output_version_id,
       om.match AS output_match
FROM artifact_edge e
LEFT JOIN artifact_version iv ON iv.tenant_id = e.tenant_id AND iv.project_id = e.project_id
                             AND iv.environment_id = e.environment_id AND iv.id = e.input_version_id
LEFT JOIN artifact_plain_match im ON im.tenant_id = e.tenant_id AND im.project_id = e.project_id
                                 AND im.environment_id = e.environment_id
                                 AND im.plain_version_id = e.input_version_id
LEFT JOIN artifact_version ov ON ov.tenant_id = e.tenant_id AND ov.project_id = e.project_id
                             AND ov.environment_id = e.environment_id AND ov.id = e.output_version_id
LEFT JOIN artifact_plain_match om ON om.tenant_id = e.tenant_id AND om.project_id = e.project_id
                                 AND om.environment_id = e.environment_id
                                 AND om.plain_version_id = e.output_version_id;
--> statement-breakpoint
REVOKE ALL ON "step_superseded", "pipeline_run", "artifact_plain_match", "artifact_edge_resolved" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "step_superseded", "pipeline_run", "artifact_plain_match", "artifact_edge_resolved" TO ctxflow_app;
--> statement-breakpoint
DO $$
DECLARE
  v text;
BEGIN
  FOREACH v IN ARRAY ARRAY['step_superseded', 'pipeline_run', 'artifact_plain_match', 'artifact_edge_resolved'] LOOP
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
END $$;
