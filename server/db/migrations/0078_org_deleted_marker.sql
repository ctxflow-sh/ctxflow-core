-- Deleting an organization or an account (M25 T4). Runs as the owner role; the purge role must exist
-- (0075).
-- 1. ctxflow_organization_deleted(tenant): is the organization marked deleted? The marker table has
--    row-level security by `app.tenant_id`, which a request that is not inside `withTenant` (the auth
--    middleware, the member trigger) never sets, so the lookup is a SECURITY DEFINER function.
-- 2. ctxflow_mark_deleted takes the organization row lock `FOR UPDATE` before it writes the marker,
--    so an insert that holds `FOR SHARE` on the row (creating a project) finishes first, or sees the
--    marker and is refused.
-- 3. A published adapter version stays frozen (0029, 0075) except for the one change a user delete
--    makes: `created_by` set to null by the foreign key (ON DELETE SET NULL). Without it, deleting
--    the account of anyone who published an adapter would fail. Nothing else of the row may change.
-- 4. member_keep_owner skips an organization that is marked deleted: deleting an account cascades to
--    its `member` rows, and the organization of a sole-member account is marked first but its row
--    stays until the purge.
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_purger;
--> statement-breakpoint
CREATE FUNCTION ctxflow_organization_deleted(p_tenant text)
RETURNS boolean
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$ SELECT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) $$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_organization_deleted(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_organization_deleted(text) TO ctxflow_app;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_mark_deleted(
  p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text
)
RETURNS timestamptz
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_now timestamptz := now();
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_mark_deleted: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    UPDATE public.environment e SET deleted_at = v_now
      WHERE e.tenant_id = p_tenant AND e.id = p_environment;
    UPDATE public.api_key k SET revoked_at = v_now
      WHERE k.tenant_id = p_tenant AND k.environment_id = p_environment AND k.revoked_at IS NULL;
  ELSIF p_scope = 'project' THEN
    PERFORM 1 FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    UPDATE public.project p SET deleted_at = v_now WHERE p.tenant_id = p_tenant AND p.id = p_project;
    UPDATE public.environment e SET deleted_at = coalesce(e.deleted_at, v_now)
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project;
    UPDATE public.api_key k SET revoked_at = v_now
      WHERE k.tenant_id = p_tenant AND k.project_id = p_project AND k.revoked_at IS NULL;
  ELSIF p_scope = 'organization' THEN
    -- Waits for a project insert that holds FOR SHARE on the row; later inserts see the marker.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR UPDATE;
    IF NOT FOUND OR EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN NULL;
    END IF;
    INSERT INTO public.organization_deletion (tenant_id, requested_at, requested_by)
      VALUES (p_tenant, v_now, p_requested_by);
    UPDATE public.project p SET deleted_at = coalesce(p.deleted_at, v_now) WHERE p.tenant_id = p_tenant;
    UPDATE public.environment e SET deleted_at = coalesce(e.deleted_at, v_now) WHERE e.tenant_id = p_tenant;
    UPDATE public.api_key k SET revoked_at = v_now WHERE k.tenant_id = p_tenant AND k.revoked_at IS NULL;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'requested', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_requested_by, v_now);
  RETURN v_now;
END
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_member_keep_owner()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, public
AS $$
BEGIN
  -- Row locks taken by the statement itself are not enough: lock the organization first.
  PERFORM 1 FROM public.organization WHERE id = OLD.organization_id FOR UPDATE;
  -- The organization is gone (cascade delete of the whole organization): nothing to protect.
  IF NOT FOUND THEN
    RETURN NULL;
  END IF;
  -- Marked deleted (its row stays until the purge): the members go with the account or the purge.
  IF public.ctxflow_organization_deleted(OLD.organization_id) THEN
    RETURN NULL;
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM public.member m
    WHERE m.organization_id = OLD.organization_id
      AND 'owner' = ANY (string_to_array(m.role, ','))
  ) THEN
    RAISE EXCEPTION 'ctxflow_last_owner: an organization needs at least one owner'
      USING ERRCODE = '23514', CONSTRAINT = 'member_keep_owner';
  END IF;
  RETURN NULL;
END;
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_adapter_version_frozen() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
AS $$
BEGIN
  IF OLD.status = 'published'
     AND NOT (TG_OP = 'DELETE' AND current_user = 'ctxflow_purger')
     AND NOT (TG_OP = 'UPDATE' AND NEW.created_by IS NULL
              AND to_jsonb(NEW) - 'created_by' = to_jsonb(OLD) - 'created_by') THEN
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
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_proc p WHERE p.proname IN ('ctxflow_mark_deleted', 'ctxflow_organization_deleted')
        AND p.proowner = 'ctxflow_purger'::regrole) <> 2 THEN
    RAISE EXCEPTION 'ctxflow_mark_deleted and ctxflow_organization_deleted must be owned by ctxflow_purger';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_organization_deleted(text)', 'EXECUTE')
     OR NOT has_function_privilege('ctxflow_app', 'public.ctxflow_organization_deleted(text)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_organization_deleted must be executable by ctxflow_app only';
  END IF;
END
$$;
