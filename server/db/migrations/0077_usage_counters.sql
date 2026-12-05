CREATE TABLE "limit_counter" (
	"tenant_id" text NOT NULL,
	"name" text NOT NULL,
	"period" date NOT NULL,
	"used" bigint DEFAULT 0 NOT NULL,
	CONSTRAINT "limit_counter_tenant_id_name_period_pk" PRIMARY KEY("tenant_id","name","period")
);
--> statement-breakpoint
CREATE TABLE "usage_counter" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"month" date NOT NULL,
	"spans" bigint DEFAULT 0 NOT NULL,
	CONSTRAINT "usage_counter_tenant_id_project_id_environment_id_month_pk" PRIMARY KEY("tenant_id","project_id","environment_id","month")
);
--> statement-breakpoint
ALTER TABLE "limit_counter" ADD CONSTRAINT "limit_counter_tenant_id_organization_id_fk" FOREIGN KEY ("tenant_id") REFERENCES "public"."organization"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "usage_counter" ADD CONSTRAINT "usage_counter_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
-- RLS by tenant only: the month total of an organization sums its counters across projects.
ALTER TABLE "usage_counter" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "usage_counter" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "usage_counter" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), ''));
--> statement-breakpoint
ALTER TABLE "limit_counter" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "limit_counter" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "limit_counter" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), ''));
--> statement-breakpoint
-- No DELETE or TRUNCATE for the app: rows go with their environment or organization (cascades).
-- The default privileges of 0002 grant them on every new table, so they are revoked here.
REVOKE DELETE, TRUNCATE ON "usage_counter", "limit_counter" FROM ctxflow_app;
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE ON "usage_counter", "limit_counter" TO ctxflow_app;
--> statement-breakpoint
DO $$
BEGIN
  IF has_table_privilege('ctxflow_app', 'public.usage_counter', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.usage_counter', 'TRUNCATE')
     OR has_table_privilege('ctxflow_app', 'public.limit_counter', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.limit_counter', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have DELETE or TRUNCATE on usage_counter or limit_counter';
  END IF;
END $$;
