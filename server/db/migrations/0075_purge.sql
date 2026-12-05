CREATE TABLE "organization_deletion" (
	"tenant_id" text PRIMARY KEY NOT NULL,
	"requested_at" timestamp with time zone DEFAULT now() NOT NULL,
	"requested_by" text
);
--> statement-breakpoint
CREATE TABLE "purge_audit" (
	"id" text PRIMARY KEY NOT NULL,
	"event" text NOT NULL,
	"scope" text NOT NULL,
	"tenant_id" text NOT NULL,
	"project_id" text,
	"environment_id" text,
	"requested_by" text,
	"requested_at" timestamp with time zone,
	"purged_at" timestamp with time zone,
	"row_counts" jsonb DEFAULT '{}'::jsonb NOT NULL,
	"complete" boolean DEFAULT false NOT NULL,
	CONSTRAINT "purge_audit_event_ck" CHECK ("purge_audit"."event" in ('requested', 'purged')),
	CONSTRAINT "purge_audit_scope_ck" CHECK ("purge_audit"."scope" in ('environment', 'project', 'organization'))
);
--> statement-breakpoint
ALTER TABLE "environment" ADD COLUMN "deleted_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "project" ADD COLUMN "deleted_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "organization_deletion" ADD CONSTRAINT "organization_deletion_tenant_id_organization_id_fk" FOREIGN KEY ("tenant_id") REFERENCES "public"."organization"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "purge_audit_tenant_idx" ON "purge_audit" USING btree ("tenant_id","requested_at");
--> statement-breakpoint
-- Purge (ADR-021, M25 T2): soft delete with a 7-day grace period, then a physical purge by a
-- SECURITY DEFINER function owned by ctxflow_purger. Runs as the owner role. The role is
-- bootstrapped (docker/initdb/01-roles.sh, or ops) because only a superuser, or an admin with
-- CREATEROLE and BYPASSRLS, can create a BYPASSRLS role.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_purger' AND rolbypassrls AND NOT rolcanlogin) THEN
    RAISE EXCEPTION 'role ctxflow_purger (NOLOGIN BYPASSRLS) is missing: create it as a superuser and GRANT it to the owner, see README "Database roles"';
  END IF;
  IF NOT pg_has_role(current_user, 'ctxflow_purger', 'SET') THEN
    RAISE EXCEPTION 'role % cannot SET ROLE ctxflow_purger: GRANT ctxflow_purger TO % WITH SET TRUE (needed to own the purge functions), see README "Database roles"', current_user, current_user;
  END IF;
END
$$;
--> statement-breakpoint
CREATE INDEX "project_deleted_idx" ON "project" ("deleted_at") WHERE "deleted_at" IS NOT NULL;
--> statement-breakpoint
CREATE INDEX "environment_deleted_idx" ON "environment" ("deleted_at") WHERE "deleted_at" IS NOT NULL;
--> statement-breakpoint
-- A deleted project or environment is invisible to the app role: the policy gets `deleted_at IS NULL`.
-- This covers the `project` and `environment` tables only (lists, gets, withEnvironment). The tables
-- under them (ledger, derived rows, consulted_item) have tenant and project policies and do not
-- follow: a read that spans a whole project must restrict `environment_id` to live environments
-- (server/utils/live-environment.ts). The app role cannot set deleted_at itself (an UPDATE must
-- leave the new row visible): ctxflow_mark_deleted below does it. WITH CHECK carries the same
-- `deleted_at IS NULL`, so the app role cannot insert a deleted row either (no grace bypass).
ALTER POLICY "tenant_isolation" ON "project"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR id = nullif(current_setting('app.project_id', true), ''))
    AND deleted_at IS NULL
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR id = nullif(current_setting('app.project_id', true), ''))
    AND deleted_at IS NULL
  );
--> statement-breakpoint
ALTER POLICY "tenant_isolation" ON "environment"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR project_id = nullif(current_setting('app.project_id', true), ''))
    AND deleted_at IS NULL

  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND (nullif(current_setting('app.project_id', true), '') IS NULL
         OR project_id = nullif(current_setting('app.project_id', true), ''))
    AND deleted_at IS NULL
  );
--> statement-breakpoint
-- organization_deletion: the app role only reads its own tenant's marker. The marker is written by
-- ctxflow_mark_deleted alone (an app-written `requested_at` would be a way to shorten the grace
-- period); an operator undoes a deletion (as the owner) within the grace period.
ALTER TABLE "organization_deletion" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "organization_deletion" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "org_deletion_select" ON "organization_deletion" FOR SELECT
  USING (tenant_id = nullif(current_setting('app.tenant_id', true), ''));
--> statement-breakpoint
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON "organization_deletion" FROM ctxflow_app;
--> statement-breakpoint
-- purge_audit: the app role only reads its own tenant's rows; the SECURITY DEFINER functions write.
ALTER TABLE "purge_audit" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "purge_audit" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "purge_audit_select" ON "purge_audit" FOR SELECT
  USING (tenant_id = nullif(current_setting('app.tenant_id', true), ''));
--> statement-breakpoint
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON "purge_audit" FROM ctxflow_app;
--> statement-breakpoint
-- What the purge role may touch: read and delete the rows of an environment's chain, and the
-- containers (environment, project, organization). The three UPDATE column grants exist only so
-- the function can lock the head and the two cursors with SELECT ... FOR UPDATE.
GRANT SELECT, DELETE ON
  "artifact_edge", "step", "pipeline", "artifact_version", "artifact", "index_event", "source_event",
  "call_operation", "context_item", "tool_call", "turn", "conversation", "signal_contribution",
  "environment_signal", "principal", "agent", "evidence_link", "normalize_skipped", "normalize_cursor",
  "adapter_version", "adapter", "span_text", "span_projection", "span_projection_cursor",
  "evidence_event", "evidence_chain_head", "api_key", "environment", "project", "organization"
  TO ctxflow_purger;
--> statement-breakpoint
GRANT UPDATE ("seq") ON "evidence_chain_head" TO ctxflow_purger;
--> statement-breakpoint
GRANT UPDATE ("updated_at") ON "normalize_cursor", "span_projection_cursor" TO ctxflow_purger;
--> statement-breakpoint
GRANT SELECT, INSERT ON "organization_deletion", "purge_audit" TO ctxflow_purger;
--> statement-breakpoint
-- Marking something deleted changes rows the policy then hides, which the app role cannot do
-- (an UPDATE must leave the new row visible), so ctxflow_mark_deleted does it.
GRANT UPDATE ("deleted_at") ON "project", "environment" TO ctxflow_purger;
--> statement-breakpoint
-- The member_keep_owner trigger (0074) runs as the caller when the organization delete cascades to
-- `member`: its `SELECT ... FOR UPDATE` on the organization row needs UPDATE on at least one column.
GRANT UPDATE ("id") ON "organization" TO ctxflow_purger;
--> statement-breakpoint
GRANT UPDATE ("revoked_at") ON "api_key" TO ctxflow_purger;
--> statement-breakpoint
-- A published adapter version is frozen (0029) for every role; the purge may delete it.
-- `current_user` is the function owner inside a SECURITY DEFINER function.
CREATE OR REPLACE FUNCTION ctxflow_adapter_version_frozen() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
AS $$
BEGIN
  IF OLD.status = 'published' AND NOT (TG_OP = 'DELETE' AND current_user = 'ctxflow_purger') THEN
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
-- The grace period lives here, once: the app role cannot shorten it.
CREATE FUNCTION ctxflow_purge_grace() RETURNS interval
LANGUAGE sql
IMMUTABLE
SET search_path = ''
AS $$ SELECT interval '7 days' $$;
--> statement-breakpoint
-- What is due: environments, then projects without environments, then organizations without
-- projects, whose deletion is older than the grace period. The time is `deleted_at` (also set on
-- the projects and environments of a deleted organization by ctxflow_mark_deleted); a row without
-- `deleted_at` is live and never due. Keys only, never content.
CREATE FUNCTION ctxflow_purge_due(p_limit integer)
RETURNS TABLE (scope text, tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT d.scope, d.tenant_id, d.project_id, d.environment_id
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
  WHERE d.since <= now() - public.ctxflow_purge_grace()
  ORDER BY d.ord, d.since, d.tenant_id, d.project_id, d.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
-- One bounded step of a purge. 'environment': locks the chain head and the two cursors (the locks
-- ingestion and the workers take), then deletes up to p_batch rows, children first (derived rows,
-- text, projection, ledger, head, keys) and, when the chain is empty, the environment. 'project'
-- and 'organization' delete the container when it is due and empty. Raises when the target is not
-- past the grace period. Writes a `purged` row to purge_audit for every step that deleted rows or
-- finished (row counts per table). Returns the rows deleted and whether the target is gone.
CREATE FUNCTION ctxflow_purge_step(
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
  IF p_scope = 'environment' THEN
    SELECT e.deleted_at INTO v_since
    FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR v_since > now() - public.ctxflow_purge_grace() THEN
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
        WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment;
      v_counts := v_counts || '{"environment": 1}';
      v_total := v_total + 1;
      v_done := true;
    END IF;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_since
    FROM public.project p
    WHERE p.tenant_id = p_tenant AND p.id = p_project;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR v_since > now() - public.ctxflow_purge_grace() THEN
      RAISE EXCEPTION 'project % is not past its grace period', p_project;
    END IF;
    DELETE FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project
        AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"project": 1}';
      v_total := 1;
    END IF;
  ELSIF p_scope = 'organization' THEN
    SELECT o.requested_at INTO v_since FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since > now() - public.ctxflow_purge_grace() THEN
      RAISE EXCEPTION 'organization % is not past its grace period', p_tenant;
    END IF;
    DELETE FROM public.organization g
      WHERE g.id = p_tenant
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
-- Soft delete (the write side of the hidden rows). Called inside the caller's `withTenant`
-- transaction: it refuses any tenant other than `app.tenant_id` of that transaction, so the app
-- role can only delete inside its own organization. Sets `deleted_at` on the target and what is
-- under it, revokes the keys, and writes the `requested` audit row (the organization marker too).
-- Returns the time, or NULL when the live target does not exist (the caller answers 404).
CREATE FUNCTION ctxflow_mark_deleted(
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
    IF EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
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
-- ACL first, owner after (see 0010): once the owner changes, the owner role can no longer REVOKE.
REVOKE ALL ON FUNCTION ctxflow_purge_due(integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_purge_due(integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_purge_step(text, text, text, text, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_purge_step(text, text, text, text, integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_mark_deleted(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_mark_deleted(text, text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_mark_deleted(text, text, text, text, text) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_purge_due(integer) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_purge_step(text, text, text, text, integer) OWNER TO ctxflow_purger;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
-- The API key lookup rejects the keys of a deleted environment even if one was left unrevoked,
-- and the normalizer sweeps (pending, stale, blocked) skip the chains of a deleted environment. Both functions belong to
-- other roles: switch to the owner (SET TRUE membership, like 0011) to redefine them.
GRANT SELECT ("id", "tenant_id", "project_id", "deleted_at") ON "environment" TO ctxflow_key_resolver, ctxflow_chain_scanner;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_key_resolver, ctxflow_chain_scanner;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_key_resolver;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_resolve_api_key(p_hash text)
RETURNS TABLE (key_id text, tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT k.id, k.tenant_id, k.project_id, k.environment_id
  FROM public.api_key k
  JOIN public.environment e
    ON e.tenant_id = k.tenant_id AND e.project_id = k.project_id AND e.id = k.environment_id
  WHERE k.hash = p_hash AND k.revoked_at IS NULL AND e.deleted_at IS NULL
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
SET LOCAL ROLE ctxflow_chain_scanner;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_pending_chains(p_limit integer)
RETURNS TABLE (tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT h.tenant_id, h.project_id, h.environment_id
  FROM public.evidence_chain_head h
  JOIN public.environment e
    ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id
  LEFT JOIN public.normalize_cursor c
    ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
  WHERE h.seq > coalesce(c.last_seq, 0)
    AND (c.retry_at IS NULL OR c.retry_at <= now())
    AND e.deleted_at IS NULL
  ORDER BY c.updated_at ASC NULLS FIRST, h.tenant_id, h.project_id, h.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_stale_chains(p_tag text, p_limit integer)
RETURNS TABLE (tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT c.tenant_id, c.project_id, c.environment_id
  FROM public.normalize_cursor c
  JOIN public.environment e
    ON e.tenant_id = c.tenant_id AND e.project_id = c.project_id AND e.id = c.environment_id
  WHERE c.last_seq > 0
    AND c.adapter_tag IS DISTINCT FROM p_tag
    AND (c.retry_at IS NULL OR c.retry_at <= now())
    AND e.deleted_at IS NULL
  ORDER BY c.updated_at ASC, c.tenant_id, c.project_id, c.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
CREATE OR REPLACE FUNCTION ctxflow_blocked_chains(p_limit integer)
RETURNS TABLE (
  tenant_id text, project_id text, environment_id text,
  attempts integer, last_error text, failed_at timestamptz, retry_at timestamptz,
  lag bigint, skipped bigint
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT c.tenant_id, c.project_id, c.environment_id,
         c.attempts, c.last_error, c.failed_at, c.retry_at,
         coalesce(h.seq, 0) - c.last_seq AS lag,
         coalesce(s.n, 0) AS skipped
  FROM public.normalize_cursor c
  JOIN public.environment e
    ON e.tenant_id = c.tenant_id AND e.project_id = c.project_id AND e.id = c.environment_id
  LEFT JOIN public.evidence_chain_head h
    ON h.tenant_id = c.tenant_id AND h.project_id = c.project_id AND h.environment_id = c.environment_id
  LEFT JOIN (
    SELECT k.tenant_id, k.project_id, k.environment_id, count(*) AS n
    FROM public.normalize_skipped k
    GROUP BY k.tenant_id, k.project_id, k.environment_id
  ) s
    ON s.tenant_id = c.tenant_id AND s.project_id = c.project_id AND s.environment_id = c.environment_id
  WHERE (c.attempts > 0 OR s.n > 0) AND e.deleted_at IS NULL
  ORDER BY c.attempts DESC, c.failed_at DESC NULLS LAST, c.tenant_id, c.project_id, c.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_key_resolver, ctxflow_chain_scanner;
--> statement-breakpoint
-- Guard (extends the one of 0006): the app role still cannot rewrite or delete evidence, nor the
-- audit; no SECURITY DEFINER function is executable by PUBLIC; the app role can run the purge
-- functions; the purge role is NOLOGIN BYPASSRLS and owns them.
DO $$
DECLARE
  bad text;
BEGIN
  IF has_table_privilege('ctxflow_app', 'public.evidence_event', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have UPDATE, DELETE or TRUNCATE on evidence_event';
  END IF;
  -- Both tables are written by the purge functions alone: an app-written row could shorten the grace
  -- period or forge the audit.
  IF has_table_privilege('ctxflow_app', 'public.purge_audit', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.purge_audit', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.purge_audit', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.purge_audit', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have INSERT, UPDATE, DELETE or TRUNCATE on purge_audit';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.organization_deletion', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.organization_deletion', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.organization_deletion', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.organization_deletion', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have INSERT, UPDATE, DELETE or TRUNCATE on organization_deletion';
  END IF;
  -- The organization step of the purge deletes the row and relies on every foreign key to it
  -- cascading (Better Auth member and invitation, project, environment, api_key, the marker).
  SELECT string_agg(c.conrelid::regclass::text || '.' || c.conname, ', ') INTO bad
  FROM pg_constraint c
  WHERE c.contype = 'f' AND c.confrelid = 'public.organization'::regclass AND c.confdeltype <> 'c';
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'foreign keys to organization that do not cascade (the organization purge would stall): %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  WHERE c.relnamespace = 'public'::regnamespace AND c.relname IN ('organization_deletion', 'purge_audit')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(p.oid::regprocedure::text, ', ') INTO bad
  FROM pg_proc p
  WHERE p.pronamespace = 'public'::regnamespace AND p.prosecdef
    AND has_function_privilege('public', p.oid, 'EXECUTE');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'SECURITY DEFINER functions executable by PUBLIC: %', bad;
  END IF;
  IF NOT (has_function_privilege('ctxflow_app', 'public.ctxflow_purge_due(integer)', 'EXECUTE')
          AND has_function_privilege('ctxflow_app', 'public.ctxflow_purge_step(text, text, text, text, integer)', 'EXECUTE')
          AND has_function_privilege('ctxflow_app', 'public.ctxflow_mark_deleted(text, text, text, text, text)', 'EXECUTE')) THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute the purge functions';
  END IF;
  IF (SELECT count(*) FROM pg_proc p WHERE p.proname IN ('ctxflow_purge_due', 'ctxflow_purge_step', 'ctxflow_mark_deleted')
        AND p.proowner = 'ctxflow_purger'::regrole) <> 3 THEN
    RAISE EXCEPTION 'the purge functions must be owned by ctxflow_purger';
  END IF;
  -- The app role must not write deleted_at (grace bypass): both policies check it on write.
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_policy pol
  JOIN pg_class c ON c.oid = pol.polrelid
  WHERE c.relnamespace = 'public'::regnamespace AND c.relname IN ('project', 'environment')
    AND pol.polname = 'tenant_isolation'
    AND (pol.polwithcheck IS NULL
         OR pg_get_expr(pol.polwithcheck, pol.polrelid) NOT LIKE '%deleted_at IS NULL%');
  IF bad IS NOT NULL OR (SELECT count(*) FROM pg_policy pol JOIN pg_class c ON c.oid = pol.polrelid
       WHERE c.relnamespace = 'public'::regnamespace AND c.relname IN ('project', 'environment')
         AND pol.polname = 'tenant_isolation') <> 2 THEN
    RAISE EXCEPTION 'the tenant_isolation WITH CHECK must reference deleted_at IS NULL on: %', coalesce(bad, 'project, environment');
  END IF;
END
$$;
