CREATE TABLE "artifact" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "artifact_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"kind" text NOT NULL,
	"artifact_ref" text NOT NULL,
	"namespaces" text[] DEFAULT '{}'::text[] NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	CONSTRAINT "artifact_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "artifact_edge" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "artifact_edge_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"trace_ref" text NOT NULL,
	"span_ref" text NOT NULL,
	"step_id" bigint,
	"input_version_id" bigint,
	"output_version_id" bigint,
	"link_confidence" text NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "artifact_edge_key_uq" UNIQUE NULLS NOT DISTINCT("tenant_id","project_id","environment_id","trace_ref","span_ref","input_version_id","output_version_id"),
	CONSTRAINT "artifact_edge_link_confidence_ck" CHECK ("artifact_edge"."link_confidence" in ('declared', 'matched', 'unobserved')),
	CONSTRAINT "artifact_edge_version_ck" CHECK ("artifact_edge"."input_version_id" is not null or "artifact_edge"."output_version_id" is not null),
	CONSTRAINT "artifact_edge_unobserved_ck" CHECK ("artifact_edge"."step_id" is not null or ("artifact_edge"."input_version_id" is not null and "artifact_edge"."output_version_id" is not null and "artifact_edge"."link_confidence" = 'unobserved'))
);
--> statement-breakpoint
CREATE TABLE "artifact_version" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "artifact_version_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"artifact_id" bigint NOT NULL,
	"version_key" text NOT NULL,
	"hash" text,
	"version_label" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	CONSTRAINT "artifact_version_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "step" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "step_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"trace_ref" text NOT NULL,
	"span_ref" text NOT NULL,
	"name" text NOT NULL,
	"status" text NOT NULL,
	"attempt" integer,
	"started_at" timestamp with time zone NOT NULL,
	"ended_at" timestamp with time zone,
	"service_name" text,
	"declared" jsonb,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "step_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id"),
	CONSTRAINT "step_status_ck" CHECK ("step"."status" in ('ok', 'failed'))
);
--> statement-breakpoint
ALTER TABLE "artifact" ADD CONSTRAINT "artifact_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_edge" ADD CONSTRAINT "artifact_edge_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_edge" ADD CONSTRAINT "artifact_edge_step_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","step_id") REFERENCES "public"."step"("tenant_id","project_id","environment_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_edge" ADD CONSTRAINT "artifact_edge_input_version_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","input_version_id") REFERENCES "public"."artifact_version"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_edge" ADD CONSTRAINT "artifact_edge_output_version_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","output_version_id") REFERENCES "public"."artifact_version"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_version" ADD CONSTRAINT "artifact_version_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "artifact_version" ADD CONSTRAINT "artifact_version_artifact_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","artifact_id") REFERENCES "public"."artifact"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "step" ADD CONSTRAINT "step_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "artifact_key_uq" ON "artifact" USING btree ("tenant_id","project_id","environment_id","kind","artifact_ref");--> statement-breakpoint
CREATE INDEX "artifact_edge_input_idx" ON "artifact_edge" USING btree ("input_version_id");--> statement-breakpoint
CREATE INDEX "artifact_edge_output_idx" ON "artifact_edge" USING btree ("output_version_id");--> statement-breakpoint
CREATE INDEX "artifact_edge_step_idx" ON "artifact_edge" USING btree ("step_id");--> statement-breakpoint
CREATE INDEX "artifact_edge_trace_idx" ON "artifact_edge" USING btree ("tenant_id","project_id","environment_id","trace_ref");--> statement-breakpoint
CREATE UNIQUE INDEX "artifact_version_key_uq" ON "artifact_version" USING btree ("artifact_id","version_key");--> statement-breakpoint
CREATE INDEX "artifact_version_hash_idx" ON "artifact_version" USING btree ("tenant_id","project_id","environment_id","hash") WHERE "artifact_version"."hash" is not null;--> statement-breakpoint
CREATE UNIQUE INDEX "step_key_uq" ON "step" USING btree ("tenant_id","project_id","environment_id","trace_ref","span_ref");

--> statement-breakpoint
-- Row level security of the four tables (pattern of 0054).
--> statement-breakpoint
ALTER TABLE "artifact" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "artifact" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "artifact"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
ALTER TABLE "artifact_version" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "artifact_version" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "artifact_version"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
ALTER TABLE "step" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "step" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "step"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
ALTER TABLE "artifact_edge" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "artifact_edge" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "artifact_edge"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Guard: fail the migration if a table lacks enforced RLS, or the app role cannot write it
-- (the grants come from the default privileges of 0002).
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['artifact', 'artifact_version', 'step', 'artifact_edge'] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                   WHERE n.nspname = 'public' AND c.relname = t
                     AND c.relrowsecurity AND c.relforcerowsecurity) THEN
      RAISE EXCEPTION '%: row level security is not enforced', t;
    END IF;
    IF NOT (has_table_privilege('ctxflow_app', 'public.' || t, 'SELECT')
            AND has_table_privilege('ctxflow_app', 'public.' || t, 'INSERT')
            AND has_table_privilege('ctxflow_app', 'public.' || t, 'UPDATE')
            AND has_table_privilege('ctxflow_app', 'public.' || t, 'DELETE')) THEN
      RAISE EXCEPTION 'ctxflow_app lacks DML privileges on %', t;
    END IF;
  END LOOP;
END
$$;
--> statement-breakpoint
-- Live versions of an artifact (ADR-019 rule 11), from the STATE the pipeline wrote: one row per
-- write of a chunk (`index_event`) or of a document or record (`source_event`), joined to its
-- artifact and version by the full chain key. `valid_to` is the next event of the same artifact in
-- the same namespace, a delete included (null: still live). Two live rows of one artifact in two
-- namespaces are what 7-3 reads as a collision (rule 12).
CREATE OR REPLACE VIEW "artifact_version_live" WITH (security_invoker = on) AS
WITH events AS (
  SELECT e.tenant_id, e.project_id, e.environment_id, 'chunk'::text AS kind,
         e.chunk_id AS artifact_ref, e.index_name AS namespace, e.op, e.observed_at, e.id,
         CASE WHEN e.text_hash IS NOT NULL THEN 'h:' || e.text_hash ELSE '' END AS version_key
  FROM index_event e
  WHERE e.origin = 'pipeline'
  UNION ALL
  SELECT s.tenant_id, s.project_id, s.environment_id, s.kind,
         s.source_id, s.source_name, s.op, s.observed_at, s.id,
         CASE WHEN s.version IS NOT NULL THEN 'v:' || s.version
              WHEN s.source_hash IS NOT NULL THEN 'h:' || s.source_hash
              ELSE '' END
  FROM source_event s
  WHERE s.origin = 'pipeline'
), spans AS (
  SELECT ev.*, lead(ev.observed_at) OVER (
    PARTITION BY ev.tenant_id, ev.project_id, ev.environment_id, ev.kind, ev.artifact_ref,
                 ev.namespace
    ORDER BY ev.observed_at, ev.id) AS valid_to
  FROM events ev
)
SELECT sp.tenant_id, sp.project_id, sp.environment_id, a.id AS artifact_id, sp.kind,
       sp.artifact_ref, sp.namespace, v.id AS artifact_version_id, v.hash,
       sp.observed_at AS valid_from, sp.valid_to
FROM spans sp
JOIN artifact a ON a.tenant_id = sp.tenant_id AND a.project_id = sp.project_id
               AND a.environment_id = sp.environment_id AND a.kind = sp.kind
               AND a.artifact_ref = sp.artifact_ref
JOIN artifact_version v ON v.tenant_id = a.tenant_id AND v.project_id = a.project_id
                       AND v.environment_id = a.environment_id AND v.artifact_id = a.id
                       AND v.version_key = sp.version_key
WHERE sp.op <> 'delete';
--> statement-breakpoint
REVOKE ALL ON "artifact_version_live" FROM PUBLIC, ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "artifact_version_live" TO ctxflow_app;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relname = 'artifact_version_live' AND c.relkind = 'v'
      AND 'security_invoker=on' = ANY (c.reloptions)) THEN
    RAISE EXCEPTION 'artifact_version_live: view without security_invoker';
  END IF;
  IF NOT has_table_privilege('ctxflow_app', 'artifact_version_live', 'SELECT')
     OR has_table_privilege('ctxflow_app', 'artifact_version_live', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'artifact_version_live', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'artifact_version_live', 'DELETE') THEN
    RAISE EXCEPTION 'artifact_version_live: the view must be SELECT-only for ctxflow_app';
  END IF;
END $$;
