-- Which traces are pipeline runs. A run of a trace (`pipeline_run_list`, kind `trace`) needs an ingestion step
-- in the trace (`ingest.parse`, `chunk`, `embed`, `upsert`, `delete`, `run` or `document`), besides having no
-- declared pipeline. A trace of record writes (`data.write`) or loose `step()` steps only is not a run. So the
-- step says what kind of span it came from: `step.kind` (the kind of the normalizer's `StepDraft`). A step can
-- be renamed with `ctxflow.step.name`, so the name is no safe signal for new rows; the normalizer writes the kind.
ALTER TABLE "step" ADD COLUMN "kind" text DEFAULT 'generic' NOT NULL;--> statement-breakpoint
ALTER TABLE "step" ADD CONSTRAINT "step_kind_ck" CHECK ("step"."kind" in ('parse', 'chunk', 'embed', 'upsert', 'delete', 'run', 'document', 'data-write', 'generic'));--> statement-breakpoint
-- Rows that exist: the kind of the default span name (a step renamed with `ctxflow.step.name` stays `generic` until
-- its trace is normalized again). The migration runs as the table owner, which has no `app.tenant_id`: `FORCE` is
-- lifted for the update and set again before the guard, all in the migration transaction.
ALTER TABLE "step" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
UPDATE "step" SET "kind" = CASE "name"
  WHEN 'ingest.parse' THEN 'parse'
  WHEN 'ingest.chunk' THEN 'chunk'
  WHEN 'ingest.embed' THEN 'embed'
  WHEN 'ingest.upsert' THEN 'upsert'
  WHEN 'ingest.delete' THEN 'delete'
  WHEN 'ingest.run' THEN 'run'
  WHEN 'ingest.document' THEN 'document'
  WHEN 'data.write' THEN 'data-write'
  ELSE 'generic' END;
--> statement-breakpoint
ALTER TABLE "step" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_class WHERE oid = 'public.step'::regclass AND relrowsecurity AND relforcerowsecurity) THEN
    RAISE EXCEPTION 'step: row level security is not enabled and forced';
  END IF;
END
$$;
--> statement-breakpoint
-- The view has the same columns, grants and `security_invoker` as in 0065 (CREATE OR REPLACE keeps them). Only the
-- second branch changes: a trace is a run when it has no declared pipeline and at least one ingestion step.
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
GROUP BY s.tenant_id, s.project_id, s.environment_id, s.trace_ref
HAVING bool_or(s.kind IN ('parse', 'chunk', 'embed', 'upsert', 'delete', 'run', 'document'));
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relname = 'pipeline_run_list' AND c.relkind = 'v'
      AND 'security_invoker=on' = ANY (c.reloptions)) THEN
    RAISE EXCEPTION 'pipeline_run_list: view without security_invoker';
  END IF;
  IF NOT has_table_privilege('ctxflow_app', 'public.pipeline_run_list', 'SELECT')
     OR has_table_privilege('ctxflow_app', 'public.pipeline_run_list', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.pipeline_run_list', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.pipeline_run_list', 'DELETE')
     OR has_table_privilege('public', 'public.pipeline_run_list', 'SELECT') THEN
    RAISE EXCEPTION 'pipeline_run_list: the view must be SELECT-only for ctxflow_app and closed to PUBLIC';
  END IF;
END
$$;
