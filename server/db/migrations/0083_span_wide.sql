-- The normalized span. `span_projection` becomes `span`, the wide table that holds what each span says
-- about itself in typed columns, and `span_projection_cursor` becomes `span_rebuild_cursor`. Renames keep
-- the rows, the row level security, the policies and the grants. The new columns are null for the
-- spans projected before this migration; they are filled when a span is projected again.
ALTER TABLE "span_projection" RENAME TO "span";
--> statement-breakpoint
ALTER TABLE "span_projection_cursor" RENAME TO "span_rebuild_cursor";
--> statement-breakpoint
ALTER SEQUENCE "span_projection_id_seq" RENAME TO "span_id_seq";
--> statement-breakpoint
ALTER TABLE "span" RENAME CONSTRAINT "span_projection_environment_fk" TO "span_environment_fk";
--> statement-breakpoint
ALTER TABLE "span_rebuild_cursor" RENAME CONSTRAINT "span_projection_cursor_environment_fk" TO "span_rebuild_cursor_environment_fk";
--> statement-breakpoint
ALTER TABLE "span_rebuild_cursor" RENAME CONSTRAINT "span_projection_cursor_tenant_id_project_id_environment_id_pk" TO "span_rebuild_cursor_tenant_id_project_id_environment_id_pk";
--> statement-breakpoint
ALTER INDEX "span_projection_identity_uq" RENAME TO "span_identity_uq";
--> statement-breakpoint
ALTER INDEX "span_projection_received_idx" RENAME TO "span_received_idx";
--> statement-breakpoint
ALTER INDEX "span_projection_trace_ref_idx" RENAME TO "span_trace_ref_idx";
--> statement-breakpoint
ALTER INDEX "span_projection_service_idx" RENAME TO "span_service_idx";
--> statement-breakpoint
ALTER INDEX "span_projection_status_idx" RENAME TO "span_status_idx";
--> statement-breakpoint
-- Typed columns of the span. All nullable: a span says only what it says.
ALTER TABLE "span" ADD COLUMN "role" text;
ALTER TABLE "span" ADD COLUMN "dialect" text;
ALTER TABLE "span" ADD COLUMN "conversation_key" text;
ALTER TABLE "span" ADD COLUMN "conversation_title" text;
ALTER TABLE "span" ADD COLUMN "end_user_ref" text;
ALTER TABLE "span" ADD COLUMN "agent_key" text;
ALTER TABLE "span" ADD COLUMN "runtime" text;
ALTER TABLE "span" ADD COLUMN "llm_provider" text;
ALTER TABLE "span" ADD COLUMN "llm_model" text;
ALTER TABLE "span" ADD COLUMN "llm_tokens_in" bigint;
ALTER TABLE "span" ADD COLUMN "llm_tokens_out" bigint;
ALTER TABLE "span" ADD COLUMN "llm_tokens_cache_read" bigint;
ALTER TABLE "span" ADD COLUMN "llm_tokens_cache_write" bigint;
ALTER TABLE "span" ADD COLUMN "llm_tokens_reasoning" bigint;
ALTER TABLE "span" ADD COLUMN "tool_name" text;
ALTER TABLE "span" ADD COLUMN "tool_kind" text;
ALTER TABLE "span" ADD COLUMN "tool_side" text;
ALTER TABLE "span" ADD COLUMN "tool_call_id" text;
ALTER TABLE "span" ADD COLUMN "tool_remote" boolean;
ALTER TABLE "span" ADD COLUMN "tool_server" text;
ALTER TABLE "span" ADD COLUMN "tool_declared_op" text;
ALTER TABLE "span" ADD COLUMN "app_protocol" text;
ALTER TABLE "span" ADD COLUMN "app_operation" text;
ALTER TABLE "span" ADD COLUMN "app_host" text;
ALTER TABLE "span" ADD COLUMN "app_port" integer;
ALTER TABLE "span" ADD COLUMN "app_target" text;
ALTER TABLE "span" ADD COLUMN "app_target_template" text;
ALTER TABLE "span" ADD COLUMN "app_system" text;
ALTER TABLE "span" ADD COLUMN "app_status_code" integer;
ALTER TABLE "span" ADD COLUMN "app_access" text;
--> statement-breakpoint
-- The request facts of a SERVER span (`http_*`, `mcp_*`, migration 0072) move into the `app_*` columns, which
-- also hold the HTTP, database and MCP calls a span makes. HTTP: method, route or path, status code.
-- MCP: the method, and for `tools/call` the tool as the target. The migration runs as the table owner,
-- which has no `app.tenant_id`: FORCE is lifted for the update and set again before the guard.
ALTER TABLE "span" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
UPDATE "span" SET
  "app_protocol" = CASE WHEN "http_method" IS NOT NULL THEN 'http' ELSE 'mcp' END,
  "app_operation" = coalesce("http_method", "mcp_method"),
  "app_target" = CASE WHEN "http_method" IS NOT NULL THEN "http_target" ELSE "mcp_tool" END,
  "app_status_code" = "http_status_code"
WHERE "http_method" IS NOT NULL OR "mcp_method" IS NOT NULL;
--> statement-breakpoint
ALTER TABLE "span" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span" DROP COLUMN "http_method", DROP COLUMN "http_target", DROP COLUMN "http_status_code", DROP COLUMN "mcp_method", DROP COLUMN "mcp_tool";
--> statement-breakpoint
-- Documents of a span: one row per retrieved or reranked document, or record read. They go with their span.
CREATE TABLE "span_document" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "span_document_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"span_id" bigint NOT NULL,
	"rank" integer NOT NULL,
	"item_ref" text NOT NULL,
	"score" double precision,
	"kind" text NOT NULL,
	"content_hash" text,
	"text_hash" text,
	"declared" jsonb,
	"verifiable" boolean DEFAULT true NOT NULL,
	"identified" boolean DEFAULT true NOT NULL
);
--> statement-breakpoint
ALTER TABLE "span_document" ADD CONSTRAINT "span_document_span_id_span_id_fk" FOREIGN KEY ("span_id") REFERENCES "public"."span"("id") ON DELETE cascade ON UPDATE no action;
--> statement-breakpoint
ALTER TABLE "span_document" ADD CONSTRAINT "span_document_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;
--> statement-breakpoint
CREATE UNIQUE INDEX "span_document_rank_uq" ON "span_document" USING btree ("span_id","rank");
--> statement-breakpoint
CREATE INDEX "span_document_item_idx" ON "span_document" USING btree ("tenant_id","project_id","environment_id","item_ref");
--> statement-breakpoint
ALTER TABLE "span_document" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "span_document" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "span_document" USING (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), '')) WITH CHECK (tenant_id = nullif(current_setting('app.tenant_id', true), '') AND project_id = nullif(current_setting('app.project_id', true), ''));
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON "span_document" TO ctxflow_app;
--> statement-breakpoint
GRANT USAGE, SELECT ON SEQUENCE "span_document_id_seq" TO ctxflow_app;
--> statement-breakpoint
-- The purge deletes the documents before the spans (the cascade of the foreign key would do it too, but
-- unbatched). The end-user erasure and the ledger retention delete spans and rely on the cascade.
GRANT SELECT, DELETE ON "span_document" TO ctxflow_purger;
--> statement-breakpoint
-- The purge and erasure functions name the tables: redefined as they were (0082 and 0079) with the
-- new names, and `span_document` in the purge list. Same owner and grants (CREATE OR REPLACE keeps them).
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
    'adapter_version', 'adapter', 'span_text', 'span_document', 'span', 'span_rebuild_cursor',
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
CREATE OR REPLACE FUNCTION ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text)
RETURNS TABLE (erasure_id text, environment_id text, traces bigint, spans bigint)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_id text := gen_random_uuid()::text;
  v_now timestamptz := now();
  v_env record;
  v_total bigint := 0;
  v_spans bigint := 0;
  v_n bigint;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: not the tenant or project of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_user IS NULL OR p_user = '' THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: empty user' USING ERRCODE = 'invalid_parameter_value';
  END IF;
  IF p_by IS NULL OR NOT EXISTS (SELECT 1 FROM public.member m
                                 WHERE m.organization_id = p_tenant AND m.user_id = p_by) THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: not a member of the organization'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  PERFORM 1 FROM public.project p
    WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NULL FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'project not found' USING ERRCODE = 'no_data_found';
  END IF;
  IF EXISTS (SELECT 1 FROM public.end_user_erasure x
             WHERE x.tenant_id = p_tenant AND x.project_id = p_project
               AND x.user_ref = p_user AND x.status = 'pending') THEN
    RAISE EXCEPTION 'an erasure for this user is already pending' USING ERRCODE = 'unique_violation';
  END IF;
  INSERT INTO public.end_user_erasure (id, tenant_id, project_id, user_ref, requested_by, requested_at)
    VALUES (v_id, p_tenant, p_project, p_user, p_by, v_now);
  FOR v_env IN
    SELECT e.id FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at IS NULL
    ORDER BY e.id
  LOOP
    INSERT INTO public.end_user_erasure_trace AS x (erasure_id, tenant_id, project_id, environment_id, trace_id)
      SELECT v_id, p_tenant, p_project, v_env.id, m.trace_id
      FROM public.ctxflow_end_user_traces(p_tenant, p_project, v_env.id, p_user) AS m(trace_id)
      ON CONFLICT DO NOTHING;
    GET DIAGNOSTICS v_n = ROW_COUNT;
    IF v_n = 0 THEN CONTINUE; END IF;
    DELETE FROM public.span s
      WHERE s.tenant_id = p_tenant AND s.project_id = p_project AND s.environment_id = v_env.id
        AND s.trace_id IN (SELECT t.trace_id FROM public.end_user_erasure_trace t
                           WHERE t.erasure_id = v_id AND t.environment_id = v_env.id);
    SELECT count(*) INTO spans FROM public.evidence_event v
      WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = v_env.id
        AND v.kind = 'span' AND v.trace_id IN (SELECT t.trace_id FROM public.end_user_erasure_trace t
                                              WHERE t.erasure_id = v_id AND t.environment_id = v_env.id);
    v_total := v_total + v_n;
    v_spans := v_spans + spans;
    erasure_id := v_id;
    environment_id := v_env.id;
    traces := v_n;
    RETURN NEXT;
  END LOOP;
  IF v_total = 0 THEN
    RAISE EXCEPTION 'nothing found for this user' USING ERRCODE = 'no_data_found';
  END IF;
  UPDATE public.end_user_erasure x
    SET counts = jsonb_build_object('traces', v_total, 'spans', v_spans)
    WHERE x.id = v_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at, row_counts)
  VALUES
    (gen_random_uuid()::text, 'requested', 'end_user', p_tenant, p_project, p_by, v_now,
     jsonb_build_object('traces', v_total, 'spans', v_spans));
END
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_erasure_step(p_id text, p_batch integer)
RETURNS TABLE (rows_done bigint, complete boolean, environment_ids text[])
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_x public.end_user_erasure%ROWTYPE;
  v_spans bigint;
  v_text bigint := 0;
  v_proj bigint := 0;
  v_left bigint;
BEGIN
  SELECT * INTO v_x FROM public.end_user_erasure x WHERE x.id = p_id FOR UPDATE;
  IF NOT FOUND OR v_x.status <> 'pending' OR v_x.requested_at > clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'erasure % is not pending and past its grace period', p_id;
  END IF;
  IF NOT (v_x.counts ? 'scanned') THEN
    INSERT INTO public.end_user_erasure_trace (erasure_id, tenant_id, project_id, environment_id, trace_id)
      SELECT p_id, u.tenant_id, u.project_id, u.environment_id, u.trace_id
      FROM public.end_user_trace u
      JOIN public.environment e
        ON e.tenant_id = u.tenant_id AND e.project_id = u.project_id AND e.id = u.environment_id
      WHERE u.tenant_id = v_x.tenant_id AND u.project_id = v_x.project_id
        AND u.user_ref = v_x.user_ref AND e.deleted_at IS NULL
        AND public.ctxflow_trace_names_user(u.tenant_id, u.project_id, u.environment_id, u.trace_id, u.user_ref)
      ON CONFLICT DO NOTHING;
    UPDATE public.end_user_erasure x SET counts = x.counts || '{"scanned": true}' WHERE x.id = p_id;
  END IF;
  WITH picked AS (
    SELECT e.id FROM public.end_user_erasure_trace t
    JOIN public.evidence_event e
      ON e.tenant_id = t.tenant_id AND e.project_id = t.project_id
     AND e.environment_id = t.environment_id AND e.trace_id = t.trace_id
    WHERE t.erasure_id = p_id AND e.redacted_at IS NULL
    LIMIT v_batch
  ), done AS (
    UPDATE public.evidence_event e
      SET payload = '{"redacted": true}'::jsonb, redacted_at = now(),
          trace_id = NULL, span_id = NULL, event_time = NULL
      WHERE e.id IN (SELECT id FROM picked)
      RETURNING 1)
  SELECT count(*) INTO v_spans FROM done;
  v_left := v_batch - v_spans;
  IF v_left > 0 THEN
    WITH picked AS (
      SELECT s.id FROM public.end_user_erasure_trace t
      JOIN public.span_text s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.span_text s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_text FROM done;
    v_left := v_left - v_text;
  END IF;
  IF v_left > 0 THEN
    WITH picked AS (
      SELECT s.id FROM public.end_user_erasure_trace t
      JOIN public.span s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.span s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_proj FROM done;
    v_left := v_left - v_proj;
  END IF;
  UPDATE public.end_user_erasure x
    SET counts = x.counts
      || jsonb_build_object('tombstoned', coalesce((x.counts ->> 'tombstoned')::bigint, 0) + v_spans)
      || jsonb_build_object('text', coalesce((x.counts ->> 'text')::bigint, 0) + v_text)
    WHERE x.id = p_id;
  rows_done := v_spans + v_text + v_proj;
  complete := v_left > 0;
  environment_ids := CASE WHEN complete THEN
    (SELECT coalesce(array_agg(DISTINCT t.environment_id), ARRAY[]::text[])
     FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id)
    ELSE ARRAY[]::text[] END;
  RETURN NEXT;
END
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_erasure_finish(p_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  v_x public.end_user_erasure%ROWTYPE;
  v_traces bigint;
  v_counts jsonb;
BEGIN
  SELECT * INTO v_x FROM public.end_user_erasure x WHERE x.id = p_id FOR UPDATE;
  IF NOT FOUND OR v_x.status <> 'pending' OR v_x.requested_at > clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'erasure % is not pending and past its grace period', p_id;
  END IF;
  IF EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.evidence_event e
         ON e.tenant_id = t.tenant_id AND e.project_id = t.project_id
        AND e.environment_id = t.environment_id AND e.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.span_text s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.span s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id) THEN
    RETURN false;
  END IF;
  SELECT count(*) INTO v_traces FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  v_counts := jsonb_build_object(
    'traces', v_traces,
    'spans', coalesce((v_x.counts ->> 'tombstoned')::bigint, 0),
    'text', coalesce((v_x.counts ->> 'text')::bigint, 0));
  -- The lookup rows of the user and of every user named in the erased traces go too.
  DELETE FROM public.end_user_trace u
    WHERE u.tenant_id = v_x.tenant_id AND u.project_id = v_x.project_id AND u.user_ref = v_x.user_ref;
  DELETE FROM public.end_user_trace u
    USING public.end_user_erasure_trace t
    WHERE t.erasure_id = p_id AND u.tenant_id = t.tenant_id AND u.project_id = t.project_id
      AND u.environment_id = t.environment_id AND u.trace_id = t.trace_id;
  DELETE FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  UPDATE public.end_user_erasure x
    SET status = 'done', user_ref = NULL, done_at = now(), counts = v_counts
    WHERE x.id = p_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at, purged_at, row_counts, complete)
  VALUES
    (gen_random_uuid()::text, 'purged', 'end_user', v_x.tenant_id, v_x.project_id,
     v_x.requested_by, v_x.requested_at, now(), v_counts, true);
  RETURN true;
END
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
DO $$
BEGIN
  IF (SELECT count(*) FROM pg_class WHERE oid IN ('public.span'::regclass, 'public.span_document'::regclass, 'public.span_rebuild_cursor'::regclass)
        AND relrowsecurity AND relforcerowsecurity) <> 3 THEN
    RAISE EXCEPTION 'span, span_document, span_rebuild_cursor: row level security is not enabled and forced';
  END IF;
  IF (SELECT count(*) FROM pg_proc p WHERE p.proname IN ('ctxflow_purge_step', 'ctxflow_erasure_request', 'ctxflow_erasure_step', 'ctxflow_erasure_finish')
        AND p.pronamespace = 'public'::regnamespace AND p.proowner = 'ctxflow_purger'::regrole AND p.prosecdef
        AND p.prosrc NOT LIKE '%span_projection%') <> 4 THEN
    RAISE EXCEPTION 'purge and erasure functions must be SECURITY DEFINER, owned by ctxflow_purger and not name span_projection';
  END IF;
END
$$;
