CREATE TABLE "index_event" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "index_event_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"index_name" text NOT NULL,
	"chunk_id" text NOT NULL,
	"op" text NOT NULL,
	"version" text,
	"level" text NOT NULL,
	"observed_at" timestamp with time zone NOT NULL,
	"since" timestamp with time zone,
	"poll_interval_s" double precision,
	"config_version" text,
	"resync" boolean DEFAULT false NOT NULL,
	"event_id" text NOT NULL,
	"text_hash" text,
	"source_id" text,
	"source_version" text,
	"source_hash" text,
	"id_mode" text,
	"chunker_version" text,
	"embed_model" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "index_event_op_ck" CHECK ("index_event"."op" in ('insert', 'update', 'delete')),
	CONSTRAINT "index_event_level_ck" CHECK ("index_event"."level" in ('N1', 'N2'))
);
--> statement-breakpoint
CREATE TABLE "source_event" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "source_event_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"source_name" text NOT NULL,
	"source_id" text NOT NULL,
	"op" text NOT NULL,
	"version" text,
	"level" text NOT NULL,
	"observed_at" timestamp with time zone NOT NULL,
	"since" timestamp with time zone,
	"poll_interval_s" double precision,
	"config_version" text,
	"resync" boolean DEFAULT false NOT NULL,
	"event_id" text NOT NULL,
	"source_hash" text,
	"etag" text,
	"last_modified" timestamp with time zone,
	"size" bigint,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "source_event_op_ck" CHECK ("source_event"."op" in ('insert', 'update', 'delete')),
	CONSTRAINT "source_event_level_ck" CHECK ("source_event"."level" in ('N1', 'N2'))
);
--> statement-breakpoint
ALTER TABLE "index_event" ADD CONSTRAINT "index_event_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "source_event" ADD CONSTRAINT "source_event_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "index_event_event_uq" ON "index_event" USING btree ("tenant_id","project_id","environment_id","event_id");--> statement-breakpoint
CREATE INDEX "index_event_chunk_idx" ON "index_event" USING btree ("tenant_id","project_id","environment_id","index_name","chunk_id","observed_at");--> statement-breakpoint
CREATE UNIQUE INDEX "source_event_event_uq" ON "source_event" USING btree ("tenant_id","project_id","environment_id","event_id");--> statement-breakpoint
CREATE INDEX "source_event_source_idx" ON "source_event" USING btree ("tenant_id","project_id","environment_id","source_name","source_id","observed_at");
--> statement-breakpoint
-- Row-level security (M11 T4). Runs as the owner role. Derived tables (rebuilt from the evidence
-- ledger, P6), like the canonical agent tables of 0008 and 0017: the app role keeps SELECT,
-- INSERT, UPDATE and DELETE (default privileges of 0002); tenant AND project must both be set
-- (fail closed).
ALTER TABLE "index_event" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "index_event" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "index_event"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
ALTER TABLE "source_event" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "source_event" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "source_event"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Guard: fail the migration if a table lacks enforced RLS, or the app role cannot write it.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('index_event', 'source_event')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('index_event', 'source_event')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
