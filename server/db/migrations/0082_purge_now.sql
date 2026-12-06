-- Delete now: purge a pending deletion before its grace period ends. Runs as the owner role; the
-- purge role must exist (0075). This migration is self-contained.
-- 1. `purge_audit.event` gets `expedited`: the request to purge a deletion now. The row is the mark:
--    ctxflow_deletion_expedited answers whether a deletion (identified by its `deleted_at`, or the
--    marker time of an organization) has one, from its own row or from the project or organization
--    above it (expediting a project takes its environments with it).
-- 2. ctxflow_expedite_deletion writes that row. It takes the same row lock as ctxflow_cancel_deletion
--    and ctxflow_purge_step (the target first), so a cancel and an expedite serialize: whichever
--    commits first wins, and a cancel after an expedite answers `purge_started`.
-- 3. ctxflow_purge_due and ctxflow_purge_step treat an expedited deletion as past its grace period;
--    nothing else of them changes. The existing step-based purge does the work.
-- 4. ctxflow_cancel_deletion refuses an expedited deletion (`purge_started`).
-- 5. ctxflow_pending_impact reads the counts that the confirmation of a delete now shows (read-only).
-- 6. ctxflow_pending_deletions and ctxflow_pending_organizations keep listing an expedited item
--    until it is physically gone, with a `purging` flag, so a reload still shows it as purging.
ALTER TABLE "purge_audit" DROP CONSTRAINT "purge_audit_event_ck";
--> statement-breakpoint
ALTER TABLE "purge_audit" ADD CONSTRAINT "purge_audit_event_ck" CHECK ("purge_audit"."event" in ('requested', 'purged', 'cancelled', 'expedited'));
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_purger;
--> statement-breakpoint
-- Was the deletion made at `p_since` expedited? An `expedited` row of the target itself, of its
-- project (for an environment) or of its organization (for an environment or a project), written
-- after `p_since`. Internal: called by the functions below, not executable by the app role.
CREATE FUNCTION ctxflow_deletion_expedited(
  p_scope text, p_tenant text, p_project text, p_environment text, p_since timestamptz
)
RETURNS boolean
LANGUAGE sql
STABLE
SET search_path = ''
AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.purge_audit a
    WHERE a.tenant_id = p_tenant AND a.event = 'expedited' AND a.requested_at >= p_since
      AND (a.scope = 'organization'
           OR (p_scope IN ('environment', 'project') AND a.scope = 'project' AND a.project_id = p_project)
           OR (p_scope = 'environment' AND a.scope = 'environment' AND a.environment_id = p_environment))
  )
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_deletion_expedited(text, text, text, text, timestamptz) FROM PUBLIC;
--> statement-breakpoint
-- Marks a pending deletion to be purged now. Returns 'expedited' (also when it already was: the call
-- is idempotent), 'forbidden' (organization: a member who is not an owner), 'not_pending' (nothing marked
-- deleted there, or an organization that is gone or that the user is not a member of), or 'parent_deleted' (the project or organization above is deleted too: expedite that
-- one). Past the grace period the purge is due anyway, so no other status is needed. Called inside the
-- caller's `withTenant` transaction: refuses a tenant other than `app.tenant_id`. The caller checks the
-- role of the user (owner or admin; the organization is checked here).
CREATE FUNCTION ctxflow_expedite_deletion(
  p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text
)
RETURNS text
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_at timestamptz;
  v_deleted timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_expedite_deletion: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  -- The same lock order as ctxflow_cancel_deletion: organization or project, then environment.
  IF p_scope = 'environment' THEN
    SELECT p.deleted_at INTO v_deleted FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project FOR SHARE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_at) THEN
      RETURN 'expedited';
    END IF;
    IF v_deleted IS NOT NULL THEN RETURN 'parent_deleted'; END IF;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_at) THEN
      RETURN 'expedited';
    END IF;
    IF EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN 'parent_deleted';
    END IF;
  ELSIF p_scope = 'organization' THEN
    -- The organization row first (the `member_keep_owner` trigger locks it before a role change),
    -- then the checks of the user. An organization that is gone, or that the user is not a member of,
    -- answers `not_pending` (404): a repeated request after the purge, and a stranger, learn nothing
    -- about the organization. Only a member who is not an owner gets `forbidden`.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR NO KEY UPDATE;
    IF p_expedited_by IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_expedited_by) THEN
      RETURN 'not_pending';
    END IF;
    IF NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_expedited_by
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN 'forbidden';
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_at) THEN
      RETURN 'expedited';
    END IF;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  -- clock_timestamp(): the row must be later than the `deleted_at` it covers, which may have
  -- committed after this transaction began.
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'expedited', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_expedited_by, clock_timestamp());
  RETURN 'expedited';
END
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_expedite_deletion(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_expedite_deletion(text, text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
-- What a "Delete now" takes with it, for the confirmation: counts only, never row data, of an
-- environment, a project or an organization that is pending deletion (the row policies hide it from
-- the app role, so the live-impact reads cannot see it). The same figures as the live impact: the
-- environments and projects covered, the spans (the sum of the chain heads' `seq`, approximate), the API
-- keys that the deletion revoked, and the last ingest. Returns one row: `status` is 'ok',
-- 'not_pending' (nothing marked deleted there; for an organization also one that is gone or that the
-- user is not a member of) or 'forbidden' (organization: a member who is not an owner); the counts are
-- null unless it is 'ok'. Called inside the caller's `withTenant` transaction: refuses a tenant other
-- than `app.tenant_id`. The caller checks the role of the user for a project and an environment.
CREATE FUNCTION ctxflow_pending_impact(
  p_scope text, p_tenant text, p_project text, p_environment text, p_user text
)
RETURNS TABLE (status text, projects bigint, environments bigint, spans numeric, active_keys bigint, last_ingest timestamptz)
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_at timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_pending_impact: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL;
  ELSIF p_scope = 'organization' THEN
    IF p_user IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m WHERE m.organization_id = p_tenant AND m.user_id = p_user) THEN
      RETURN QUERY SELECT 'not_pending'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
      RETURN;
    END IF;
    IF NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_user
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN QUERY SELECT 'forbidden'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
      RETURN;
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  IF v_at IS NULL THEN
    RETURN QUERY SELECT 'not_pending'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
    RETURN;
  END IF;
  RETURN QUERY
  WITH env AS (
    SELECT e.tenant_id, e.project_id, e.id FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.deleted_at IS NOT NULL
      AND (p_scope = 'organization' OR e.project_id = p_project)
      AND (p_scope <> 'environment' OR e.id = p_environment)
  )
  SELECT 'ok'::text,
    CASE WHEN p_scope = 'organization'
         THEN (SELECT count(*) FROM public.project p WHERE p.tenant_id = p_tenant AND p.deleted_at IS NOT NULL) END,
    CASE WHEN p_scope = 'environment' THEN NULL ELSE (SELECT count(*) FROM env) END,
    (SELECT coalesce(sum(h.seq), 0) FROM public.evidence_chain_head h
       JOIN env e ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id),
    (SELECT count(*) FROM public.api_key k
       JOIN env e ON e.tenant_id = k.tenant_id AND e.project_id = k.project_id AND e.id = k.environment_id
       WHERE k.revoked_at = v_at),
    (SELECT max((SELECT ev.received_at FROM public.evidence_event ev
                 WHERE ev.tenant_id = h.tenant_id AND ev.project_id = h.project_id
                   AND ev.environment_id = h.environment_id AND ev.seq = h.seq))
       FROM public.evidence_chain_head h
       JOIN env e ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id);
END
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_pending_impact(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_impact(text, text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
-- What is due (see 0075), plus what was expedited. Expedited targets come first, so a long queue of
-- due targets cannot hold them back behind the LIMIT.
CREATE OR REPLACE FUNCTION ctxflow_purge_due(p_limit integer)
RETURNS TABLE (scope text, tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT x.scope, x.tenant_id, x.project_id, x.environment_id
  FROM (
  SELECT d.*, public.ctxflow_deletion_expedited(d.scope, d.tenant_id, d.project_id, d.environment_id, d.since) AS expedited
  FROM (
    SELECT 1 AS ord, 'environment'::text AS scope, e.tenant_id, e.project_id::text AS project_id,
           e.id::text AS environment_id, e.deleted_at AS since
    FROM public.environment e
    WHERE e.deleted_at IS NOT NULL
    UNION ALL
    SELECT 2, 'project'::text, p.tenant_id, p.id, NULL::text, p.deleted_at
    FROM public.project p
    WHERE p.deleted_at IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id)
    UNION ALL
    SELECT 3, 'organization'::text, o.tenant_id, NULL::text, NULL::text, o.requested_at
    FROM public.organization_deletion o
    WHERE NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = o.tenant_id)
  ) d
  ) x
  WHERE x.since <= now() - public.ctxflow_purge_grace() OR x.expedited
  ORDER BY x.expedited DESC, x.ord, x.since, x.tenant_id, x.project_id, x.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_purge_step(
  p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer
)
RETURNS TABLE (rows_deleted bigint, finished boolean)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_since timestamptz;
  v_tables constant text[] := ARRAY[
    'artifact_edge', 'step', 'pipeline', 'artifact_version', 'artifact', 'index_event', 'source_event',
    'call_operation', 'context_item', 'tool_call', 'turn', 'conversation', 'signal_contribution',
    'environment_signal', 'principal', 'agent', 'evidence_link', 'normalize_skipped', 'normalize_cursor',
    'adapter_version', 'adapter', 'span_text', 'span_projection', 'span_projection_cursor',
    'evidence_event', 'evidence_chain_head', 'api_key'];
  v_table text;
  v_n bigint;
  v_remaining bigint := v_batch;
  v_total bigint := 0;
  v_counts jsonb := '{}';
  v_done boolean := false;
  v_by text;
  v_at timestamptz;
BEGIN
  -- A deletion that was expedited (ctxflow_expedite_deletion) counts as past its grace period.
  -- Lock order (the same as ctxflow_cancel_deletion, 0080): the row of the target first (the
  -- environment; the project; the organization, then its marker), then, for an environment, its chain
  -- head and cursors. The row is locked BEFORE `deleted_at` is read, so a restore that holds the
  -- lock commits first and this step then sees the target live and raises; and the final DELETEs
  -- of the containers re-check the mark, so nothing restored is ever deleted.
  IF p_scope = 'environment' THEN
    SELECT e.deleted_at INTO v_since
    FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR (v_since > now() - public.ctxflow_purge_grace()
        AND NOT public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_since)) THEN
      RAISE EXCEPTION 'environment % is not past its grace period', p_environment;
    END IF;
    -- The locks of ingestion (head) and of the workers (cursors).
    PERFORM 1 FROM public.evidence_chain_head h
      WHERE h.tenant_id = p_tenant AND h.project_id = p_project AND h.environment_id = p_environment FOR UPDATE;
    PERFORM 1 FROM public.normalize_cursor c
      WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment FOR UPDATE;
    PERFORM 1 FROM public.span_projection_cursor c
      WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment FOR UPDATE;
    FOREACH v_table IN ARRAY v_tables LOOP
      EXECUTE format(
        'WITH d AS (DELETE FROM public.%1$I WHERE ctid IN (SELECT x.ctid FROM public.%1$I x '
        'WHERE x.tenant_id = $1 AND x.project_id = $2 AND x.environment_id = $3 LIMIT $4) RETURNING 1) '
        'SELECT count(*) FROM d', v_table)
        INTO v_n USING p_tenant, p_project, p_environment, v_remaining;
      IF v_n > 0 THEN
        v_counts := v_counts || jsonb_build_object(v_table, v_n);
        v_total := v_total + v_n;
        v_remaining := v_remaining - v_n;
      END IF;
      EXIT WHEN v_remaining <= 0;
    END LOOP;
    IF v_remaining > 0 THEN
      DELETE FROM public.environment e
        WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
          AND e.deleted_at IS NOT NULL;
      v_counts := v_counts || '{"environment": 1}';
      v_total := v_total + 1;
      v_done := true;
    END IF;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_since
    FROM public.project p
    WHERE p.tenant_id = p_tenant AND p.id = p_project
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR (v_since > now() - public.ctxflow_purge_grace()
        AND NOT public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_since)) THEN
      RAISE EXCEPTION 'project % is not past its grace period', p_project;
    END IF;
    DELETE FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"project": 1}';
      v_total := 1;
    END IF;
  ELSIF p_scope = 'organization' THEN
    PERFORM 1 FROM public.organization g WHERE g.id = p_tenant FOR NO KEY UPDATE;
    SELECT o.requested_at INTO v_since FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since > now() - public.ctxflow_purge_grace()
       AND NOT public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_since) THEN
      RAISE EXCEPTION 'organization % is not past its grace period', p_tenant;
    END IF;
    DELETE FROM public.organization g
      WHERE g.id = p_tenant
        AND EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = g.id)
        AND NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = g.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"organization": 1}';
      v_total := 1;
    END IF;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;

  IF v_total > 0 THEN
    -- Who asked, and when: the earliest request that covers the target.
    SELECT a.requested_by, a.requested_at INTO v_by, v_at
    FROM public.purge_audit a
    WHERE a.event = 'requested' AND a.tenant_id = p_tenant
      AND (
        (p_scope = 'environment' AND ((a.scope = 'environment' AND a.environment_id = p_environment)
          OR (a.scope = 'project' AND a.project_id = p_project) OR a.scope = 'organization'))
        OR (p_scope = 'project' AND ((a.scope = 'project' AND a.project_id = p_project) OR a.scope = 'organization'))
        OR (p_scope = 'organization' AND a.scope = 'organization'))
    ORDER BY a.requested_at
    LIMIT 1;
    INSERT INTO public.purge_audit
      (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at, purged_at, row_counts, complete)
    VALUES
      (gen_random_uuid()::text, 'purged', p_scope, p_tenant, p_project, p_environment, v_by, v_at, now(), v_counts, v_done);
  END IF;
  RETURN QUERY SELECT v_total, v_done;
END
$$;
--> statement-breakpoint
-- The cancel of 0080, which also answers `purge_started` for an expedited deletion (a purge now cannot be undone).
CREATE OR REPLACE FUNCTION ctxflow_cancel_deletion(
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
                    AND a.environment_id = p_environment AND a.purged_at >= v_at)
       OR public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_at) THEN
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
       OR public.ctxflow_deletion_purged(p_tenant, p_project, v_at)
       OR public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_at) THEN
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
       OR public.ctxflow_deletion_purged(p_tenant, NULL, v_at)
       OR public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_at) THEN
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
-- The listings of 0080 with a `purging` column: an expedited item stays listed until it is gone, even
-- after its purge started. The return type changes, so the functions are dropped and created again.
DROP FUNCTION ctxflow_pending_deletions(text, text, text);
--> statement-breakpoint
CREATE FUNCTION ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text)
RETURNS TABLE (id text, name text, deleted_at timestamptz, purging boolean)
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
      SELECT s.id, s.name, s.deleted_at, s.purging FROM (
        SELECT e.id, e.name, e.deleted_at,
               public.ctxflow_deletion_expedited('environment', p_tenant, p_project, e.id, e.deleted_at) AS purging
        FROM public.environment e
        WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at IS NOT NULL
      ) s
      WHERE s.purging
         OR (s.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
             AND NOT EXISTS (SELECT 1 FROM public.purge_audit a
                             WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.scope = 'environment'
                               AND a.environment_id = s.id AND a.purged_at >= s.deleted_at))
      ORDER BY s.deleted_at DESC, s.id;
  ELSIF p_scope = 'project' THEN
    RETURN QUERY
      SELECT s.id, s.name, s.deleted_at, s.purging FROM (
        SELECT p.id, p.name, p.deleted_at,
               public.ctxflow_deletion_expedited('project', p_tenant, p.id, NULL, p.deleted_at) AS purging
        FROM public.project p
        WHERE p.tenant_id = p_tenant AND p.deleted_at IS NOT NULL
          AND NOT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant)
      ) s
      WHERE s.purging
         OR (s.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
             AND NOT public.ctxflow_deletion_purged(p_tenant, s.id, s.deleted_at))
      ORDER BY s.deleted_at DESC, s.id;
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
DROP FUNCTION ctxflow_pending_organizations(text);
--> statement-breakpoint
CREATE FUNCTION ctxflow_pending_organizations(p_user text)
RETURNS TABLE (id text, name text, requested_at timestamptz, purging boolean)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT s.id, s.name, s.requested_at, s.purging FROM (
    SELECT o.id, o.name, d.requested_at, d.tenant_id,
           public.ctxflow_deletion_expedited('organization', d.tenant_id, NULL, NULL, d.requested_at) AS purging
    FROM public.member m
    JOIN public.organization_deletion d ON d.tenant_id = m.organization_id
    JOIN public.organization o ON o.id = m.organization_id
    WHERE m.user_id = p_user AND 'owner' = ANY (string_to_array(m.role, ','))
  ) s
  WHERE s.purging
     OR (s.requested_at > clock_timestamp() - public.ctxflow_purge_grace()
         AND NOT public.ctxflow_deletion_purged(s.tenant_id, NULL, s.requested_at))
  ORDER BY s.requested_at DESC, s.id
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_pending_organizations(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_organizations(text) TO ctxflow_app;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
DO $$
DECLARE
  bad text;
BEGIN
  IF (SELECT count(*) FROM pg_proc p
      WHERE p.proname IN ('ctxflow_expedite_deletion', 'ctxflow_deletion_expedited', 'ctxflow_pending_impact', 'ctxflow_purge_due',
                          'ctxflow_purge_step', 'ctxflow_cancel_deletion', 'ctxflow_pending_deletions',
                          'ctxflow_pending_organizations')
        AND p.proowner = 'ctxflow_purger'::regrole AND p.prosecdef <> (p.proname = 'ctxflow_deletion_expedited')) <> 8 THEN
    RAISE EXCEPTION 'the purge-now functions must be owned by ctxflow_purger (SECURITY DEFINER, but the helper)';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_expedite_deletion(text, text, text, text, text)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_pending_impact(text, text, text, text, text)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_deletion_expedited(text, text, text, text, timestamptz)', 'EXECUTE')
     OR has_function_privilege('ctxflow_app', 'public.ctxflow_deletion_expedited(text, text, text, text, timestamptz)', 'EXECUTE')
     OR NOT (has_function_privilege('ctxflow_app', 'public.ctxflow_expedite_deletion(text, text, text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_pending_impact(text, text, text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_pending_deletions(text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_pending_organizations(text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_cancel_deletion(text, text, text, text, text)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_purge_due(integer)', 'EXECUTE')
             AND has_function_privilege('ctxflow_app', 'public.ctxflow_purge_step(text, text, text, text, integer)', 'EXECUTE')) THEN
    RAISE EXCEPTION 'the purge-now functions must be executable by ctxflow_app only (the helper by nobody)';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.purge_audit', 'INSERT') THEN
    RAISE EXCEPTION 'ctxflow_app must not write purge_audit';
  END IF;
  SELECT string_agg(p.oid::regprocedure::text, ', ') INTO bad
  FROM pg_proc p
  WHERE p.pronamespace = 'public'::regnamespace AND p.prosecdef
    AND has_function_privilege('public', p.oid, 'EXECUTE');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'SECURITY DEFINER functions executable by PUBLIC: %', bad;
  END IF;
END
$$;
