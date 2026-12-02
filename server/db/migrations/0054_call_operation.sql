-- Every HTTP, database and MCP call, in a turn or as app traffic (6-2, T3). `call_operation` is a
-- derived, per-trace table (rebuilt by `trace_ref`); `tool_call` gains the MCP server, the declared
-- operation and the observed access; `source_event` gains the trace and span of the `data.write`
-- that reported it (never part of the chain key). The table is new and empty: no data to reset.
-- It joins the derived tables the replay clears (`server/normalize/reset.ts`).
CREATE TABLE "call_operation" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "call_operation_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"trace_ref" text NOT NULL,
	"span_ref" text NOT NULL,
	"turn_id" bigint,
	"tool_call_id" bigint,
	"llm_call_ref" text,
	"service_name" text,
	"protocol" text NOT NULL,
	"side" text NOT NULL,
	"pair_id" text,
	"operation" text,
	"scheme" text,
	"host" text,
	"port" integer,
	"target" text,
	"target_template" text,
	"template_derived" boolean DEFAULT false NOT NULL,
	"system" text,
	"server_name" text,
	"status_code" integer,
	"status" text,
	"declared_operation" text,
	"access" text NOT NULL,
	"protocol_call" boolean DEFAULT false NOT NULL,
	"model_transport" boolean DEFAULT false NOT NULL,
	"started_at" timestamp with time zone NOT NULL,
	"ended_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "call_operation_protocol_ck" CHECK ("call_operation"."protocol" in ('http', 'db', 'mcp')),
	CONSTRAINT "call_operation_side_ck" CHECK ("call_operation"."side" in ('client', 'server')),
	CONSTRAINT "call_operation_declared_operation_ck" CHECK ("call_operation"."declared_operation" in ('read', 'write', 'update', 'delete')),
	CONSTRAINT "call_operation_access_ck" CHECK ("call_operation"."access" in ('read', 'write', 'unknown'))
);
--> statement-breakpoint
ALTER TABLE "tool_call" ADD COLUMN "server_name" text;--> statement-breakpoint
ALTER TABLE "tool_call" ADD COLUMN "access" text;--> statement-breakpoint
ALTER TABLE "tool_call" ADD COLUMN "declared_operation" text;--> statement-breakpoint
ALTER TABLE "source_event" ADD COLUMN "trace_ref" text;--> statement-breakpoint
ALTER TABLE "source_event" ADD COLUMN "span_ref" text;--> statement-breakpoint
ALTER TABLE "call_operation" ADD CONSTRAINT "call_operation_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "call_operation" ADD CONSTRAINT "call_operation_turn_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","turn_id") REFERENCES "public"."turn"("tenant_id","project_id","environment_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "call_operation" ADD CONSTRAINT "call_operation_tool_call_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","tool_call_id") REFERENCES "public"."tool_call"("tenant_id","project_id","environment_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "call_operation_key_uq" ON "call_operation" USING btree ("tenant_id","project_id","environment_id","trace_ref","span_ref");--> statement-breakpoint
CREATE INDEX "call_operation_started_idx" ON "call_operation" USING btree ("tenant_id","project_id","environment_id","started_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "call_operation_turn_idx" ON "call_operation" USING btree ("turn_id");--> statement-breakpoint
CREATE INDEX "call_operation_tool_call_idx" ON "call_operation" USING btree ("tool_call_id");--> statement-breakpoint
CREATE INDEX "call_operation_agg_idx" ON "call_operation" USING btree ("tenant_id","project_id","environment_id","service_name","protocol","host","target_template","started_at");--> statement-breakpoint
ALTER TABLE "tool_call" ADD CONSTRAINT "tool_call_access_ck" CHECK ("tool_call"."access" in ('read', 'write', 'unknown'));--> statement-breakpoint
ALTER TABLE "tool_call" ADD CONSTRAINT "tool_call_declared_operation_ck" CHECK ("tool_call"."declared_operation" in ('read', 'write', 'update', 'delete'));
--> statement-breakpoint
ALTER TABLE "call_operation" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "call_operation" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "call_operation"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Guard: fail the migration if the table lacks enforced RLS, or the app role cannot write it
-- (the grants come from the default privileges of 0002).
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                 WHERE n.nspname = 'public' AND c.relname = 'call_operation'
                   AND c.relrowsecurity AND c.relforcerowsecurity) THEN
    RAISE EXCEPTION 'call_operation: row level security is not enforced';
  END IF;
  IF NOT (has_table_privilege('ctxflow_app', 'public.call_operation', 'SELECT')
          AND has_table_privilege('ctxflow_app', 'public.call_operation', 'INSERT')
          AND has_table_privilege('ctxflow_app', 'public.call_operation', 'UPDATE')
          AND has_table_privilege('ctxflow_app', 'public.call_operation', 'DELETE')) THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on call_operation';
  END IF;
END
$$;
