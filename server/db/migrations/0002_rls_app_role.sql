-- Application role and row-level security (M05 T6, ADR-004).
-- This migration runs as the owner role (DATABASE_MIGRATION_URL). The app connects as
-- ctxflow_app (NUXT_DATABASE_URL): not the owner, NOBYPASSRLS, DML only.

-- The role normally exists already (docker/initdb/01-app-role.sh, or created by ops with a
-- password). No password is ever stored in a migration; without one the role cannot log in.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_app') THEN
    CREATE ROLE ctxflow_app LOGIN NOBYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE;
  END IF;
END
$$;
--> statement-breakpoint
GRANT USAGE ON SCHEMA public TO ctxflow_app;
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ctxflow_app;
--> statement-breakpoint
-- Tables created by later migrations get the same DML grants. RLS is still opt-in per tenant table.
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ctxflow_app;
--> statement-breakpoint
-- Tenant tables. Better Auth tables stay global (no RLS).
-- app.tenant_id / app.project_id are set per transaction by withTenant(); an unset or empty
-- setting becomes NULL, the comparison is never true and no row is visible (fail closed).
ALTER TABLE "project" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "project" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "project"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR id = nullif(current_setting('app.project_id', true), ''))
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR id = nullif(current_setting('app.project_id', true), ''))
  );
--> statement-breakpoint
ALTER TABLE "environment" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "environment" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "environment"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR project_id = nullif(current_setting('app.project_id', true), ''))
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR project_id = nullif(current_setting('app.project_id', true), ''))
  );
