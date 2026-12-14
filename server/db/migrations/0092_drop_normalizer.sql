-- ONE-WAY MIGRATION. The normalizer is gone: every read computes from `span` and its child tables
-- at read time, so the derived model it wrote is dropped with no backfill and no way back (the
-- old rows were test data). Rolling back means restoring a backup taken before this migration.
--
-- Dropped: the derived views, the SQL functions that read them (lineage, provenance, chunk
-- resolution, the normalizer chain scans), the derived tables (with their RLS policies, grants,
-- indexes and sequences) and the enum types only they used. `ctxflow_purge_step` is redefined
-- without the derived tables and the normalizer cursor.
DROP VIEW IF EXISTS "context_item_lineage" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "context_item_resolved" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "chunk_interval" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "source_change_lag" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "source_publication" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "artifact_edge_open" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "pipeline_run_list" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "metric_m3" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "metric_m4" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "metric_m5" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "consulted_item" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "omission" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "step_omission" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "step_superseded" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "artifact_version_live" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "artifact_plain_match" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "artifact_edge_resolved" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "artifact_collision" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "pipeline_run" CASCADE;--> statement-breakpoint
DROP VIEW IF EXISTS "metric_turn" CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS lineage_verdict(text,text,text,text,text,text,text,text,text,timestamp with time zone,boolean,boolean) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS c6_turn_items(bigint) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS c6_slice(text,text,text,timestamp with time zone,timestamp with time zone,bigint) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS live_chunk_in_range(text,text,text,timestamp with time zone,timestamp with time zone) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS retrieved_chunk_ref(text,text,text,timestamp with time zone,timestamp with time zone) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS chunk_ref_of(text,text,text,text,text,timestamp with time zone) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS artifact_state_at(text,text,text,bigint[],bigint[],timestamp with time zone) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS artifact_of_item(text,text,text,bigint) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS artifact_consumers(text,text,text,bigint[],integer) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS provenance_walk(text,text,text,text,bigint[],bigint[],integer,integer) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS env_has_pipeline(text,text,text) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS env_has_s10(text,text,text,text) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS item_event_kind(text) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS bound_key(text) CASCADE;--> statement-breakpoint
-- The chain scanner functions belong to ctxflow_chain_scanner (0010, 0019, 0075). The owner role holds that
-- role with SET but without INHERIT, so only the function owner can drop them where the schema has another
-- owner (a managed Postgres): drop them as that role.
SET LOCAL ROLE ctxflow_chain_scanner;--> statement-breakpoint
DROP FUNCTION IF EXISTS ctxflow_pending_chains(integer) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS ctxflow_stale_chains(text,integer) CASCADE;--> statement-breakpoint
DROP FUNCTION IF EXISTS ctxflow_blocked_chains(integer) CASCADE;--> statement-breakpoint
RESET ROLE;--> statement-breakpoint
-- Same owner and grants as before (CREATE OR REPLACE keeps them): it runs as its owner.
GRANT CREATE ON SCHEMA public TO ctxflow_purger;--> statement-breakpoint
SET LOCAL ROLE ctxflow_purger;--> statement-breakpoint
CREATE OR REPLACE FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer)
 RETURNS TABLE(rows_deleted bigint, finished boolean)
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_since timestamptz;
  v_tables constant text[] := ARRAY[
    'adapter_version', 'adapter', 'span_text', 'span_document', 'span_artifact_ref', 'span_artifact_pair', 'span_chunk', 'span_link',
    'span_event', 'span', 'span_rebuild_cursor',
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
    -- The locks of ingestion (head) and of the span rebuild (cursor).
    PERFORM 1 FROM public.evidence_chain_head h
      WHERE h.tenant_id = p_tenant AND h.project_id = p_project AND h.environment_id = p_environment FOR UPDATE;
    PERFORM 1 FROM public.span_rebuild_cursor c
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
$function$;--> statement-breakpoint
RESET ROLE;--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;--> statement-breakpoint
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_proc p WHERE p.proname = 'ctxflow_purge_step'
        AND p.pronamespace = 'public'::regnamespace AND p.proowner = 'ctxflow_purger'::regrole AND p.prosecdef
        AND p.prosrc NOT LIKE '%''turn''%' AND p.prosrc NOT LIKE '%normalize_cursor%') <> 1 THEN
    RAISE EXCEPTION 'ctxflow_purge_step must be SECURITY DEFINER, owned by ctxflow_purger and name no derived table';
  END IF;
END
$$;--> statement-breakpoint
DROP TABLE IF EXISTS "agent" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "principal" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "conversation" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "turn" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "tool_call" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "call_operation" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "context_item" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "environment_signal" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "signal_contribution" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "normalize_cursor" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "evidence_link" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "normalize_skipped" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "index_event" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "source_event" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "artifact_edge" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "artifact_version" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "artifact" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "pipeline" CASCADE;--> statement-breakpoint
DROP TABLE IF EXISTS "step" CASCADE;--> statement-breakpoint
DROP TYPE IF EXISTS "public"."entity_kind";--> statement-breakpoint
DROP TYPE IF EXISTS "public"."signal_kind";
