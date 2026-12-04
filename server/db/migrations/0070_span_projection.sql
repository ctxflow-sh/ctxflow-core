CREATE TABLE "span_projection" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "span_projection_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"trace_id" text NOT NULL,
	"span_id" text NOT NULL,
	"trace_ref" text NOT NULL,
	"span_ref" text NOT NULL,
	"parent_span_id" text,
	"name" text NOT NULL,
	"kind" text NOT NULL,
	"service_name" text,
	"scope_name" text,
	"scope_version" text,
	"started_at" timestamp with time zone,
	"ended_at" timestamp with time zone,
	"received_at" timestamp with time zone NOT NULL,
	"duration_ms" double precision,
	"status" text NOT NULL,
	"seq" bigint NOT NULL
);
--> statement-breakpoint
CREATE TABLE "span_projection_cursor" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"last_seq" bigint DEFAULT 0 NOT NULL,
	"attempted_at" timestamp with time zone,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "span_projection_cursor_tenant_id_project_id_environment_id_pk" PRIMARY KEY("tenant_id","project_id","environment_id")
);
--> statement-breakpoint
ALTER TABLE "span_projection" ADD CONSTRAINT "span_projection_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "span_projection_cursor" ADD CONSTRAINT "span_projection_cursor_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "span_projection_identity_uq" ON "span_projection" USING btree ("tenant_id","project_id","environment_id","trace_id","span_id");--> statement-breakpoint
CREATE INDEX "span_projection_received_idx" ON "span_projection" USING btree ("tenant_id","project_id","environment_id","received_at","id");--> statement-breakpoint
CREATE INDEX "span_projection_trace_ref_idx" ON "span_projection" USING btree ("tenant_id","project_id","environment_id","trace_ref");--> statement-breakpoint
CREATE INDEX "span_projection_service_idx" ON "span_projection" USING btree ("tenant_id","project_id","environment_id","service_name","received_at");--> statement-breakpoint
CREATE INDEX "span_projection_status_idx" ON "span_projection" USING btree ("tenant_id","project_id","environment_id","status","received_at");--> statement-breakpoint
ALTER TABLE "span_projection" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_projection" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_projection" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), ''));
--> statement-breakpoint
ALTER TABLE "span_projection_cursor" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_projection_cursor" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_projection_cursor" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), ''));
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON "span_projection", "span_projection_cursor" TO ctxflow_app;
--> statement-breakpoint
GRANT USAGE, SELECT ON SEQUENCE "span_projection_id_seq" TO ctxflow_app;
