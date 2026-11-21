-- API keys: row-level security and the pre-tenant lookup (M05 T7, ADR-004).
-- Runs as the owner role (DATABASE_MIGRATION_URL).

ALTER TABLE "api_key" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "api_key" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_isolation" ON "api_key"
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
--> statement-breakpoint
-- Lookup before the tenant is known (ingestion). The owner is NOSUPERUSER, so a SECURITY DEFINER
-- function owned by it would still obey FORCE RLS. It is owned by ctxflow_key_resolver instead:
-- NOLOGIN, BYPASSRLS, and SELECT on a few columns of api_key only. Creating a BYPASSRLS role
-- needs a superuser, so the role is bootstrapped (docker/initdb/01-roles.sh, or ops), not here.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_key_resolver' AND rolbypassrls AND NOT rolcanlogin) THEN
    RAISE EXCEPTION 'role ctxflow_key_resolver (NOLOGIN BYPASSRLS) is missing: create it as a superuser and GRANT it to the owner, see README "Database roles"';
  END IF;
END
$$;
--> statement-breakpoint
GRANT SELECT (id, tenant_id, project_id, environment_id, hash, revoked_at) ON "api_key" TO ctxflow_key_resolver;
--> statement-breakpoint
CREATE FUNCTION ctxflow_resolve_api_key(p_hash text)
RETURNS TABLE (key_id text, tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = pg_catalog, public
AS $$
  SELECT k.id, k.tenant_id, k.project_id, k.environment_id
  FROM public.api_key k
  WHERE k.hash = p_hash AND k.revoked_at IS NULL
$$;
--> statement-breakpoint
-- ALTER FUNCTION OWNER needs CREATE on the schema for the new owner: grant it only for this step.
GRANT CREATE ON SCHEMA public TO ctxflow_key_resolver;
--> statement-breakpoint
ALTER FUNCTION ctxflow_resolve_api_key(text) OWNER TO ctxflow_key_resolver;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_key_resolver;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_resolve_api_key(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_resolve_api_key(text) TO ctxflow_app;
