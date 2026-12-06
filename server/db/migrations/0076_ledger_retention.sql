CREATE TABLE "evidence_chain_floor" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"seq" bigint NOT NULL,
	"hash" text NOT NULL,
	"received_at" timestamp with time zone NOT NULL,
	"cut_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "evidence_chain_floor_tenant_id_project_id_environment_id_pk" PRIMARY KEY("tenant_id","project_id","environment_id")
);
--> statement-breakpoint
DROP INDEX "evidence_event_content_uq";--> statement-breakpoint
ALTER TABLE "environment" ADD COLUMN "ledger_retention_days" integer;--> statement-breakpoint
ALTER TABLE "evidence_chain_floor" ADD CONSTRAINT "evidence_chain_floor_tenant_project_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "evidence_event_content_idx" ON "evidence_event" USING btree ("tenant_id","project_id","environment_id","kind","content_hash","seq") WHERE "evidence_event"."kind" <> 'span';--> statement-breakpoint
CREATE INDEX "evidence_event_received_idx" ON "evidence_event" USING btree ("tenant_id","project_id","environment_id","received_at","seq");--> statement-breakpoint
ALTER TABLE "environment" ADD CONSTRAINT "environment_ledger_retention_ck" CHECK ("environment"."ledger_retention_days" is null or "environment"."ledger_retention_days" between 1 and 3650);--> statement-breakpoint
-- Ledger retention (ADR-021). Runs as the owner role (DATABASE_MIGRATION_URL).
--
-- The floor table: the app role reads it (verifyChain), it never writes it. Only
-- ctxflow_ledger_trim, below, writes it, in the same statement flow that deletes ledger rows.
ALTER TABLE "evidence_chain_floor" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_chain_floor" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON "evidence_chain_floor" FROM ctxflow_app;
--> statement-breakpoint
CREATE POLICY "floor_select" ON "evidence_chain_floor" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- The purge role: NOLOGIN, BYPASSRLS, owns the trim function only. 0075_purge creates the same role
-- (and docker/initdb/01-roles.sh): it normally exists already and this block is then a no-op. Creating a BYPASSRLS role needs a superuser: with a plain
-- owner role the role has to be bootstrapped (docker/initdb/01-roles.sh, or ops).
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_purger') THEN
    BEGIN
      CREATE ROLE ctxflow_purger NOLOGIN BYPASSRLS;
    EXCEPTION WHEN insufficient_privilege THEN
      RAISE EXCEPTION 'role ctxflow_purger (NOLOGIN BYPASSRLS) is missing: create it as a superuser and GRANT it to the owner, see README "Database roles"';
    END;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_purger' AND rolbypassrls AND NOT rolcanlogin) THEN
    RAISE EXCEPTION 'role ctxflow_purger must be NOLOGIN BYPASSRLS';
  END IF;
END
$$;
--> statement-breakpoint
GRANT SELECT, DELETE ON "evidence_event" TO ctxflow_purger;
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE ON "evidence_chain_floor" TO ctxflow_purger;
--> statement-breakpoint
GRANT SELECT (tenant_id, project_id, id, ledger_retention_days) ON "environment" TO ctxflow_purger;
--> statement-breakpoint
-- Deletes the oldest ledger events of one chain, at most p_limit per call, never past p_upto, and
-- stores the new floor (seq, hash and received_at of the last deleted event) in the same call, so
-- a crash leaves a floor that matches what is left. It is the only way to delete evidence: the
-- app role has no DELETE. The function is a gate, not a trust in the caller:
--   * the chain must be the one the transaction is scoped to (app.tenant_id, app.project_id);
--   * the environment must have a retention, and every event to delete must be older than the
--     UTC day boundary of (now - retention days); otherwise it fails and deletes nothing;
--   * events go in seq order from the start of the chain, so the rest is always a gapless suffix.
-- Returns the number of events deleted (0 when there is nothing to delete).
CREATE FUNCTION ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer)
RETURNS integer
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
AS $$
DECLARE
  days integer;
  cutoff timestamptz;
  n integer;
  too_new integer;
  last_seq bigint;
  last_hash text;
  last_at timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: the chain is not the one of the transaction';
  END IF;
  IF p_limit < 1 OR p_limit > 10000 THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: p_limit must be between 1 and 10000';
  END IF;
  SELECT e.ledger_retention_days INTO days
  FROM public.environment e
  WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_env;
  IF days IS NULL THEN
    RETURN 0;
  END IF;
  cutoff := date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => days)) AT TIME ZONE 'UTC';
  SELECT count(*), count(*) FILTER (WHERE b.received_at >= cutoff), max(b.seq)
  INTO n, too_new, last_seq
  FROM (
    SELECT v.seq, v.received_at
    FROM public.evidence_event v
    WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env
      AND v.seq <= p_upto
    ORDER BY v.seq
    LIMIT p_limit
  ) b;
  IF n = 0 THEN
    RETURN 0;
  END IF;
  IF too_new > 0 THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: events newer than the retention cut';
  END IF;
  SELECT v.hash, v.received_at INTO last_hash, last_at
  FROM public.evidence_event v
  WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env AND v.seq = last_seq;
  INSERT INTO public.evidence_chain_floor AS f (tenant_id, project_id, environment_id, seq, hash, received_at, cut_at)
  VALUES (p_tenant, p_project, p_env, last_seq, last_hash, last_at, now())
  ON CONFLICT (tenant_id, project_id, environment_id) DO UPDATE
    SET seq = excluded.seq, hash = excluded.hash, received_at = excluded.received_at, cut_at = excluded.cut_at
    WHERE f.seq < excluded.seq;
  DELETE FROM public.evidence_event v
  WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env
    AND v.seq <= last_seq;
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END
$$;
--> statement-breakpoint
-- ACL first, owner after (see 0010).
REVOKE ALL ON FUNCTION ctxflow_ledger_trim(text, text, text, bigint, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_ledger_trim(text, text, text, bigint, integer) TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_ledger_trim(text, text, text, bigint, integer) OWNER TO ctxflow_purger;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
-- Guard (same as 0006, repeated): the app role still cannot rewrite evidence, cannot write the
-- floor, and RLS is enforced on the floor; PUBLIC cannot run the trim function.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND (c.relname LIKE 'evidence\_%')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.evidence_event', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have UPDATE, DELETE or TRUNCATE on evidence_event';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.evidence_chain_floor', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.evidence_chain_floor', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_chain_floor', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_chain_floor', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must only read evidence_chain_floor';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_ledger_trim(text, text, text, bigint, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim is executable by PUBLIC';
  END IF;
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_ledger_trim(text, text, text, bigint, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_ledger_trim';
  END IF;
END
$$;
