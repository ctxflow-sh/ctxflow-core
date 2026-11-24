CREATE TABLE "usage_unevaluated" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "usage_unevaluated_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"turn_trace_id" text NOT NULL,
	"reason" text NOT NULL,
	"skipped_items" integer NOT NULL,
	"source_trace_id" text NOT NULL,
	"source_span_ref" text NOT NULL,
	"source_started_at" timestamp with time zone NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "usage_unevaluated_items_ck" CHECK ("usage_unevaluated"."skipped_items" >= 0)
);
--> statement-breakpoint
ALTER TABLE "usage_unevaluated" ADD CONSTRAINT "usage_unevaluated_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "usage_unevaluated_key_uq" ON "usage_unevaluated" USING btree ("tenant_id","project_id","environment_id","turn_trace_id","reason");--> statement-breakpoint
CREATE INDEX "usage_unevaluated_source_idx" ON "usage_unevaluated" USING btree ("tenant_id","project_id","environment_id","source_trace_id");
--> statement-breakpoint
-- Row-level security, as `usage_assessment` (0017). Runs as the owner role. Derived table
-- (rebuilt from the evidence ledger, P6): the app role keeps SELECT, INSERT, UPDATE and DELETE
-- (default privileges of 0002); tenant AND project must both be set (fail closed).
ALTER TABLE "usage_unevaluated" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "usage_unevaluated" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "usage_unevaluated"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Guard: fail the migration if the table lacks enforced RLS, or the app role cannot write it.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('usage_unevaluated')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('usage_unevaluated')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
