-- License tables move to their own schema, `licensing`, and get a table for the cert of one
-- organization (Cloud). Product tables never join the license tables. The tables of 0082 and 0083 keep
-- their data, grants and constraints (ALTER TABLE ... SET SCHEMA); the app role needs USAGE on the
-- schema and, for the new table, the same DML grants the default privileges of 0002 give in `public`.
CREATE SCHEMA "licensing";
--> statement-breakpoint
ALTER TABLE "public"."instance" SET SCHEMA "licensing";
--> statement-breakpoint
ALTER TABLE "public"."instance_license" SET SCHEMA "licensing";
--> statement-breakpoint
ALTER TABLE "public"."license_iat_seen" SET SCHEMA "licensing";
--> statement-breakpoint
CREATE TABLE "licensing"."org_license" (
	"org_id" text PRIMARY KEY NOT NULL,
	"cert_raw" text NOT NULL,
	"license_id" text NOT NULL,
	"iat" bigint NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
--> statement-breakpoint
ALTER TABLE "licensing"."org_license" ADD CONSTRAINT "org_license_org_id_organization_id_fk" FOREIGN KEY ("org_id") REFERENCES "public"."organization"("id") ON DELETE cascade ON UPDATE no action;
--> statement-breakpoint
GRANT USAGE ON SCHEMA "licensing" TO ctxflow_app;
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA "licensing" TO ctxflow_app;
--> statement-breakpoint
ALTER DEFAULT PRIVILEGES IN SCHEMA "licensing" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ctxflow_app;
--> statement-breakpoint
-- Tenant table: RLS on org_id, forced for the owner too. An unset app.tenant_id sees and writes nothing
-- (fail closed). Read and written through withTenant().
ALTER TABLE "licensing"."org_license" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "licensing"."org_license" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "licensing"."org_license"
  USING (org_id = nullif(current_setting('app.tenant_id', true), ''))
  WITH CHECK (org_id = nullif(current_setting('app.tenant_id', true), ''));
--> statement-breakpoint
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'licensing' AND c.relkind = 'r'
    AND c.relname = 'org_license'
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'licensing' AND c.relkind = 'r'
    AND c.relname IN ('instance', 'instance_license', 'license_iat_seen', 'org_license')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
  IF NOT has_schema_privilege('ctxflow_app', 'licensing', 'USAGE') THEN
    RAISE EXCEPTION 'ctxflow_app lacks USAGE on schema licensing';
  END IF;
END
$$;
