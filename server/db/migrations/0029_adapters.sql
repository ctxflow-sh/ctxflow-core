CREATE TABLE "adapter" (
	"id" text PRIMARY KEY NOT NULL,
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"name" text NOT NULL,
	"kind" text NOT NULL,
	"created_by" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "adapter_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "adapter_version" (
	"id" text PRIMARY KEY NOT NULL,
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"adapter_id" text NOT NULL,
	"status" text NOT NULL,
	"document" jsonb NOT NULL,
	"digest" text,
	"config_version" text,
	"signature" text,
	"key_id" text,
	"schema_id" text,
	"created_by" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"published_at" timestamp with time zone,
	CONSTRAINT "adapter_version_status_ck" CHECK ("adapter_version"."status" in ('draft', 'published')),
	CONSTRAINT "adapter_version_published_ck" CHECK ("adapter_version"."status" = 'draft' or ("adapter_version"."digest" is not null and "adapter_version"."config_version" is not null
        and "adapter_version"."signature" is not null and "adapter_version"."key_id" is not null and "adapter_version"."schema_id" is not null and "adapter_version"."published_at" is not null))
);
--> statement-breakpoint
ALTER TABLE "adapter" ADD CONSTRAINT "adapter_created_by_user_id_fk" FOREIGN KEY ("created_by") REFERENCES "public"."user"("id") ON DELETE set null ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "adapter" ADD CONSTRAINT "adapter_tenant_project_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "adapter_version" ADD CONSTRAINT "adapter_version_created_by_user_id_fk" FOREIGN KEY ("created_by") REFERENCES "public"."user"("id") ON DELETE set null ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "adapter_version" ADD CONSTRAINT "adapter_version_adapter_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","adapter_id") REFERENCES "public"."adapter"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "adapter_environment_name_uq" ON "adapter" USING btree ("environment_id","name");--> statement-breakpoint
CREATE UNIQUE INDEX "adapter_version_one_draft_uq" ON "adapter_version" USING btree ("adapter_id") WHERE "adapter_version"."status" = 'draft';--> statement-breakpoint
CREATE UNIQUE INDEX "adapter_version_config_version_uq" ON "adapter_version" USING btree ("adapter_id","config_version") WHERE "adapter_version"."status" = 'published';--> statement-breakpoint
CREATE INDEX "adapter_version_published_idx" ON "adapter_version" USING btree ("environment_id","adapter_id","published_at") WHERE "adapter_version"."status" = 'published';--> statement-breakpoint
-- Control plane adapters (M11 T5): row-level security, immutability of published versions and
-- guards. The statements below run as the owner role, like 0017. Tenant AND project must both
-- be set (fail closed); open them with withTenant(ctx, fn, { projectId }).
ALTER TABLE "adapter" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "adapter" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "adapter_version" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "adapter_version" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "adapter"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "adapter_version"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- A published version is frozen: no UPDATE and no DELETE, for any role (the owner too, since
-- triggers are not bypassed). Drafts stay mutable; publishing is an UPDATE of a draft row.
CREATE FUNCTION ctxflow_adapter_version_frozen() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
AS $$
BEGIN
  IF OLD.status = 'published' THEN
    RAISE EXCEPTION 'adapter_version % is published and immutable', OLD.id
      USING ERRCODE = 'restrict_violation';
  END IF;
  IF TG_OP = 'DELETE' THEN
    RETURN OLD;
  END IF;
  RETURN NEW;
END
$$;
--> statement-breakpoint
CREATE TRIGGER adapter_version_frozen
  BEFORE UPDATE OR DELETE ON "adapter_version"
  FOR EACH ROW EXECUTE FUNCTION ctxflow_adapter_version_frozen();
--> statement-breakpoint
-- Guard: enforced RLS and DML privileges for the app role.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('adapter', 'adapter_version')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('adapter', 'adapter_version')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
