-- The wide span, second part: the step and pipeline columns, the observer event columns and two child
-- tables of `span`. The columns are null for the spans projected before this migration; they are filled
-- when a span is projected again.
-- `span_artifact_ref` (the input and output artifacts of a step span) and `span_chunk` (the chunk ids of an
-- `ingest.*` span) belong to a span like `span_document`: the foreign key to `span` cascades, so the
-- ledger retention and the end-user erasure, which delete spans, delete these rows with them. The purge
-- deletes them before the spans (unbatched cascade would do it too).
CREATE TABLE "span_artifact_ref" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "span_artifact_ref_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"span_id" bigint NOT NULL,
	"direction" text NOT NULL,
	"position" integer NOT NULL,
	"artifact_kind" text NOT NULL,
	"artifact_ref" text NOT NULL,
	"version_label" text,
	"version_hash" text
);
--> statement-breakpoint
CREATE TABLE "span_chunk" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "span_chunk_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"span_id" bigint NOT NULL,
	"position" integer NOT NULL,
	"chunk_id" text NOT NULL,
	"text_hash" text
);
--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_name" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_attempt" integer;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_derivation" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_status" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "pipeline_ref" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "pipeline_name" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "pipeline_parent_ref" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_version_label" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "step_version_hash" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_op" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_level" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_event_id" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_observed_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_since" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_poll_interval_s" double precision;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_config_version" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_resync" boolean;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_version" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_index_name" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_chunk_id" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_text_hash" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_source_name" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_source_id" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_source_version" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_source_hash" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_source_kind" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_etag" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_last_modified" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_size" bigint;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_id_mode" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_chunker_version" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_embed_model" text;--> statement-breakpoint
ALTER TABLE "span" ADD COLUMN "obs_data_source" text;--> statement-breakpoint
ALTER TABLE "span_artifact_ref" ADD CONSTRAINT "span_artifact_ref_span_id_span_id_fk" FOREIGN KEY ("span_id") REFERENCES "public"."span"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "span_artifact_ref" ADD CONSTRAINT "span_artifact_ref_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "span_chunk" ADD CONSTRAINT "span_chunk_span_id_span_id_fk" FOREIGN KEY ("span_id") REFERENCES "public"."span"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "span_chunk" ADD CONSTRAINT "span_chunk_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "span_artifact_ref_position_uq" ON "span_artifact_ref" USING btree ("span_id","direction","position");--> statement-breakpoint
CREATE INDEX "span_artifact_ref_artifact_idx" ON "span_artifact_ref" USING btree ("tenant_id","project_id","environment_id","artifact_kind","artifact_ref");--> statement-breakpoint
CREATE UNIQUE INDEX "span_chunk_position_uq" ON "span_chunk" USING btree ("span_id","position");--> statement-breakpoint
CREATE INDEX "span_chunk_chunk_idx" ON "span_chunk" USING btree ("tenant_id","project_id","environment_id","chunk_id");
--> statement-breakpoint
ALTER TABLE "span_artifact_ref" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_artifact_ref" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_artifact_ref" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), ''));
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON "span_artifact_ref" TO ctxflow_app;
--> statement-breakpoint
GRANT USAGE, SELECT ON SEQUENCE "span_artifact_ref_id_seq" TO ctxflow_app;
--> statement-breakpoint
GRANT SELECT, DELETE ON "span_artifact_ref" TO ctxflow_purger;
--> statement-breakpoint
ALTER TABLE "span_chunk" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_chunk" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_chunk" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), ''));
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON "span_chunk" TO ctxflow_app;
--> statement-breakpoint
GRANT USAGE, SELECT ON SEQUENCE "span_chunk_id_seq" TO ctxflow_app;
--> statement-breakpoint
GRANT SELECT, DELETE ON "span_chunk" TO ctxflow_purger;
--> statement-breakpoint
-- The purge function names the tables: redefined as it was (0083) with the two new tables in the list
-- before `span`. Same owner and grants (CREATE OR REPLACE keeps them).
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_purger;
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
    'adapter_version', 'adapter', 'span_text', 'span_document', 'span_artifact_ref', 'span_chunk', 'span',
    'span_rebuild_cursor',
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
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_class WHERE oid IN ('public.span_artifact_ref'::regclass, 'public.span_chunk'::regclass)
        AND relrowsecurity AND relforcerowsecurity) <> 2 THEN
    RAISE EXCEPTION 'span_artifact_ref, span_chunk: row level security is not enabled and forced';
  END IF;
  IF (SELECT count(*) FROM pg_policies WHERE schemaname = 'public' AND policyname = 'tenant_project_isolation'
        AND tablename IN ('span_artifact_ref', 'span_chunk')) <> 2 THEN
    RAISE EXCEPTION 'span_artifact_ref, span_chunk: policy tenant_project_isolation is missing';
  END IF;
  IF (SELECT count(*) FROM pg_proc p WHERE p.proname = 'ctxflow_purge_step'
        AND p.pronamespace = 'public'::regnamespace AND p.proowner = 'ctxflow_purger'::regrole AND p.prosecdef
        AND p.prosrc LIKE '%''span_artifact_ref'', ''span_chunk''%') <> 1 THEN
    RAISE EXCEPTION 'ctxflow_purge_step must be SECURITY DEFINER, owned by ctxflow_purger and purge span_artifact_ref and span_chunk';
  END IF;
END
$$;
