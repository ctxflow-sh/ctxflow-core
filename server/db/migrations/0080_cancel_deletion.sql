-- Cancel a deletion. Runs as the owner role; the purge role must exist (0075).
-- 1. `purge_audit.event` gets `cancelled`: a restore, or the cancel of an end-user erasure.
-- 2. ctxflow_cancel_deletion undoes a pending deletion of an environment, a project or an
--    organization inside the grace period, and only while the purge has not started (no `purged`
--    row for the target). It clears the marks, gives back the API keys that the deletion revoked
--    (`revoked_at` equal to the deletion time: ctxflow_mark_deleted uses one clock for both) and
--    writes the `cancelled` audit row. It returns a status; the caller maps it to an HTTP error.
--    It refuses once the grace period is over (the same clock as `ctxflow_purge_due`), so a restore
--    and a purge are never eligible together; the purge step (0081) takes the same row lock first.
-- 3. ctxflow_pending_deletions and ctxflow_pending_organizations list what a restore can bring
--    back. The row policies hide deleted rows from the app role and stay as they are.
-- 4. ctxflow_erasure_cancel writes a `cancelled` audit row, as the request writes a `requested` one.
ALTER TABLE "purge_audit" DROP CONSTRAINT "purge_audit_event_ck";
--> statement-breakpoint
ALTER TABLE "purge_audit" ADD CONSTRAINT "purge_audit_event_ck" CHECK ("purge_audit"."event" in ('requested', 'purged', 'cancelled'));
--> statement-breakpoint
-- The organization restore deletes the marker; the listing reads the role of a member.
GRANT DELETE ON "organization_deletion" TO ctxflow_purger;
--> statement-breakpoint
GRANT SELECT ("role") ON "member" TO ctxflow_purger;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_purger;
--> statement-breakpoint
-- Did the purge delete something that belongs to the deletion made at `p_since`? A `purged` row of
-- the project (or, with no project, of the tenant) written after `p_since`, leaving out the
-- environments (or projects) that were deleted on their own before it: their purge is another
-- deletion. Internal: called by the functions below, not executable by the app role.
CREATE FUNCTION ctxflow_deletion_purged(p_tenant text, p_project text, p_since timestamptz)
RETURNS boolean
LANGUAGE sql
STABLE
SET search_path = ''
AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.purge_audit a
    WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.purged_at >= p_since
      AND CASE WHEN p_project IS NULL THEN a.scope IN ('environment', 'project', 'organization')
               ELSE a.scope IN ('environment', 'project') AND a.project_id = p_project END
      AND NOT EXISTS (
        SELECT 1 FROM public.purge_audit r
        WHERE r.tenant_id = p_tenant AND r.event = 'requested' AND r.requested_at < p_since
          -- A delete that was cancelled later (then deleted again) is not an independent one.
          AND NOT EXISTS (SELECT 1 FROM public.purge_audit c
                          WHERE c.tenant_id = p_tenant AND c.event = 'cancelled' AND c.scope = r.scope
                            AND c.requested_at > r.requested_at
                            AND c.project_id IS NOT DISTINCT FROM r.project_id
                            AND c.environment_id IS NOT DISTINCT FROM r.environment_id)
          AND ((r.scope = 'environment' AND a.scope = 'environment' AND r.environment_id = a.environment_id)
               OR (p_project IS NULL AND r.scope = 'project' AND a.scope IN ('environment', 'project')
                   AND r.project_id = a.project_id)))
  )
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_deletion_purged(text, text, timestamptz) FROM PUBLIC;
--> statement-breakpoint
-- Returns 'restored', 'forbidden' (organization: the user is not an owner), 'not_pending' (nothing marked deleted there), 'parent_deleted' (the project
-- or the organization above is deleted too) or 'purge_started' (the grace period is over, or a
-- `purged` row of this deletion exists: the purge may have deleted rows already). Called inside the caller's `withTenant` transaction: refuses
-- a tenant other than `app.tenant_id`. The caller checks the role of the user.
CREATE FUNCTION ctxflow_cancel_deletion(
  p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text
)
RETURNS text
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_now timestamptz := now();
  v_at timestamptz;
  v_deleted timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_cancel_deletion: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  -- Lock order: organization or project, then environment (as the deletion).
  IF p_scope = 'environment' THEN
    SELECT p.deleted_at INTO v_deleted FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project FOR SHARE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF v_deleted IS NOT NULL THEN RETURN 'parent_deleted'; END IF;
    -- The lock is taken: a purge step waits for it and then sees `deleted_at` null.
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR EXISTS (SELECT 1 FROM public.purge_audit a
                  WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.scope = 'environment'
                    AND a.environment_id = p_environment AND a.purged_at >= v_at) THEN
      RETURN 'purge_started';
    END IF;
    UPDATE public.environment e SET deleted_at = NULL
      WHERE e.tenant_id = p_tenant AND e.id = p_environment;
    UPDATE public.api_key k SET revoked_at = NULL
      WHERE k.tenant_id = p_tenant AND k.environment_id = p_environment AND k.revoked_at = v_at;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN 'parent_deleted';
    END IF;
    -- Lock the environments of this deletion before the clock check (project, then environment,
    -- as ctxflow_mark_deleted): a purge step of one of them that started at the end of the grace
    -- period either committed already (and its `purged` row shows below) or waits for this restore.
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at = v_at FOR NO KEY UPDATE;
    -- Past the grace period the purge may run (the project row lock is held, so a step waits).
    -- A `purged` row of this deletion is a safety net: an earlier, unrelated purge does not count.
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR public.ctxflow_deletion_purged(p_tenant, p_project, v_at) THEN
      RETURN 'purge_started';
    END IF;
    UPDATE public.project p SET deleted_at = NULL WHERE p.tenant_id = p_tenant AND p.id = p_project;
    UPDATE public.environment e SET deleted_at = NULL
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at = v_at;
    UPDATE public.api_key k SET revoked_at = NULL
      WHERE k.tenant_id = p_tenant AND k.project_id = p_project AND k.revoked_at = v_at;
  ELSIF p_scope = 'organization' THEN
    -- The organization row first (the `member_keep_owner` trigger locks it before a role change),
    -- then the owner check, so the role cannot change between the check and the restore. Owner
    -- only (the roles may be comma-separated). A missing organization also answers `forbidden`.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR NO KEY UPDATE;
    IF p_cancelled_by IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_cancelled_by
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN 'forbidden';
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    -- Lock the projects, then the environments, of this deletion before the clock check (see above).
    PERFORM 1 FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.deleted_at = v_at FOR NO KEY UPDATE;
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.deleted_at = v_at FOR NO KEY UPDATE;
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR public.ctxflow_deletion_purged(p_tenant, NULL, v_at) THEN
      RETURN 'purge_started';
    END IF;
    DELETE FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    UPDATE public.project p SET deleted_at = NULL WHERE p.tenant_id = p_tenant AND p.deleted_at = v_at;
    UPDATE public.environment e SET deleted_at = NULL WHERE e.tenant_id = p_tenant AND e.deleted_at = v_at;
    UPDATE public.api_key k SET revoked_at = NULL WHERE k.tenant_id = p_tenant AND k.revoked_at = v_at;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'cancelled', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_cancelled_by, v_now);
  RETURN 'restored';
END
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_cancel_deletion(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_cancel_deletion(text, text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
-- The environments of a project, or the projects of the tenant, that are marked deleted and that a
-- restore can still bring back (no `purged` row). `p_scope` is the kind listed. Same tenant check.
CREATE FUNCTION ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text)
RETURNS TABLE (id text, name text, deleted_at timestamptz)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_pending_deletions: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    RETURN QUERY
      SELECT e.id, e.name, e.deleted_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at IS NOT NULL
        AND e.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
        AND NOT EXISTS (SELECT 1 FROM public.purge_audit a
                        WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.scope = 'environment'
                          AND a.environment_id = e.id AND a.purged_at >= e.deleted_at)
      ORDER BY e.deleted_at DESC, e.id;
  ELSIF p_scope = 'project' THEN
    RETURN QUERY
      SELECT p.id, p.name, p.deleted_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.deleted_at IS NOT NULL
        AND p.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
        AND NOT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant)
        AND NOT public.ctxflow_deletion_purged(p_tenant, p.id, p.deleted_at)
      ORDER BY p.deleted_at DESC, p.id;
  ELSE
    RAISE EXCEPTION 'ctxflow_pending_deletions: scope must be environment or project';
  END IF;
END
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_pending_deletions(text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_deletions(text, text, text) TO ctxflow_app;
--> statement-breakpoint
-- The organizations of a user (as owner) that are marked deleted and that a restore can still
-- bring back. A deleted organization cannot be the active one, so there is no tenant to check:
-- the caller passes the id of the user of its session.
CREATE FUNCTION ctxflow_pending_organizations(p_user text)
RETURNS TABLE (id text, name text, requested_at timestamptz)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT o.id, o.name, d.requested_at
  FROM public.member m
  JOIN public.organization_deletion d ON d.tenant_id = m.organization_id
  JOIN public.organization o ON o.id = m.organization_id
  WHERE m.user_id = p_user AND 'owner' = ANY (string_to_array(m.role, ','))
    AND d.requested_at > clock_timestamp() - public.ctxflow_purge_grace()
    AND NOT public.ctxflow_deletion_purged(d.tenant_id, NULL, d.requested_at)
  ORDER BY d.requested_at DESC, o.id
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_pending_organizations(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_organizations(text) TO ctxflow_app;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text)
RETURNS TABLE (environment_id text)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_id text;
  v_at timestamptz;
  v_started boolean;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_erasure_cancel: not the tenant or project of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_by IS NULL OR NOT EXISTS (SELECT 1 FROM public.member m
                                 WHERE m.organization_id = p_tenant AND m.user_id = p_by) THEN
    RAISE EXCEPTION 'ctxflow_erasure_cancel: not a member of the organization'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  SELECT x.id, x.requested_at, x.counts ? 'scanned' INTO v_id, v_at, v_started FROM public.end_user_erasure x
    WHERE x.tenant_id = p_tenant AND x.project_id = p_project
      AND x.user_ref = p_user AND x.status = 'pending'
    FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'no pending erasure for this user' USING ERRCODE = 'no_data_found';
  END IF;
  IF v_started OR v_at <= clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'the grace period is over' USING ERRCODE = 'object_not_in_prerequisite_state';
  END IF;
  RETURN QUERY SELECT DISTINCT t.environment_id FROM public.end_user_erasure_trace t
    WHERE t.erasure_id = v_id ORDER BY 1;
  DELETE FROM public.end_user_erasure_trace t WHERE t.erasure_id = v_id;
  UPDATE public.end_user_erasure x
    SET status = 'cancelled', user_ref = NULL, cancelled_at = now(), cancelled_by = p_by
    WHERE x.id = v_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'cancelled', 'end_user', p_tenant, p_project, p_by, now());
END
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_proc p
      WHERE p.proname IN ('ctxflow_cancel_deletion', 'ctxflow_pending_deletions', 'ctxflow_pending_organizations', 'ctxflow_deletion_purged')
        AND p.proowner = 'ctxflow_purger'::regrole) <> 4 THEN
    RAISE EXCEPTION 'the cancel and listing functions must be owned by ctxflow_purger';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_cancel_deletion(text, text, text, text, text)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_pending_deletions(text, text, text)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_pending_organizations(text)', 'EXECUTE')
     OR has_function_privilege('ctxflow_app', 'public.ctxflow_deletion_purged(text, text, timestamptz)', 'EXECUTE')
     OR NOT (has_function_privilege('ctxflow_app', 'public.ctxflow_cancel_deletion(text, text, text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_pending_deletions(text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_pending_organizations(text)', 'EXECUTE')) THEN
    RAISE EXCEPTION 'the cancel and listing functions must be executable by ctxflow_app only';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.organization_deletion', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.purge_audit', 'INSERT') THEN
    RAISE EXCEPTION 'ctxflow_app must not write organization_deletion or purge_audit';
  END IF;
END
$$;
