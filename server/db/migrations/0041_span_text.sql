CREATE TABLE "span_text" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "span_text_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"seq" bigint NOT NULL,
	"trace_id" text NOT NULL,
	"span_id" text NOT NULL,
	"started_at" timestamp with time zone,
	"location" text NOT NULL,
	"position" integer NOT NULL,
	"key" text NOT NULL,
	"value" text,
	"bytes" integer NOT NULL,
	"truncated" boolean DEFAULT false NOT NULL,
	"omitted_keys" text[],
	"received_at" timestamp with time zone DEFAULT now() NOT NULL,
	"expired_at" timestamp with time zone,
	CONSTRAINT "span_text_location_ck" CHECK ("span_text"."location" in ('span', 'event', 'link', 'status')),
	CONSTRAINT "span_text_state_ck" CHECK ("span_text"."value" is not null or "span_text"."expired_at" is not null or "span_text"."truncated"),
	CONSTRAINT "span_text_bytes_ck" CHECK ("span_text"."bytes" >= 0 and "span_text"."position" >= 0)
);
--> statement-breakpoint
ALTER TABLE "environment" ADD COLUMN "custody_mode" text;--> statement-breakpoint
ALTER TABLE "project" ADD COLUMN "store_text" boolean DEFAULT true NOT NULL;--> statement-breakpoint
ALTER TABLE "project" ADD COLUMN "text_retention_days" integer DEFAULT 30 NOT NULL;--> statement-breakpoint
ALTER TABLE "span_text" ADD CONSTRAINT "span_text_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "span_text_span_idx" ON "span_text" USING btree ("tenant_id","project_id","environment_id","trace_id","span_id");--> statement-breakpoint
CREATE INDEX "span_text_live_idx" ON "span_text" USING btree ("tenant_id","project_id","received_at") WHERE "span_text"."value" is not null;--> statement-breakpoint
ALTER TABLE "environment" ADD CONSTRAINT "environment_custody_mode_ck" CHECK ("environment"."custody_mode" in ('off', 'on', 'collector'));--> statement-breakpoint
ALTER TABLE "project" ADD CONSTRAINT "project_text_retention_ck" CHECK ("project"."text_retention_days" between 1 and 3650);
--> statement-breakpoint
-- Text of the spans (ADR-014, M13 T13). Content attributes that the project lets in («Store text»,
-- `project.store_text`, on by default and for every existing project) are kept in `span_text`,
-- apart from the evidence ledger, so the sweep can delete them when the retention of the project
-- (`project.text_retention_days`, 30 by default) passes without touching the hash chain. The
-- sweep keeps the row (key, size) and nulls the text, so a reader can say "expired".
-- `environment.custody_mode` is the custody mode the SDK last declared (`ctxflow.custody.mode`).
-- Row-level security as `usage_unevaluated` (0038): tenant AND project must both be set (fail
-- closed). The app role keeps SELECT, INSERT, UPDATE and DELETE (default privileges of 0002).
ALTER TABLE "span_text" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_text" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_text"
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
    AND c.relname IN ('span_text')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('span_text')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
