-- Evidence ledger: row-level security and append-only grants (M05 T9).
-- Runs as the owner role (DATABASE_MIGRATION_URL).

-- Append-only: the app role keeps SELECT and INSERT only. The default privileges of 0002 granted
-- UPDATE and DELETE, so they are revoked explicitly (TRUNCATE is revoked for safety).
REVOKE UPDATE, DELETE, TRUNCATE ON "evidence_event" FROM ctxflow_app;
--> statement-breakpoint
ALTER TABLE "evidence_event" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_event" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
-- Tenant AND project must both be set (fail closed). There is no UPDATE or DELETE policy, so
-- with FORCE not even the owner role can change or delete a row.
CREATE POLICY "ledger_select" ON "evidence_event" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "ledger_insert" ON "evidence_event" FOR INSERT
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Chain head: the app role needs UPDATE (SELECT ... FOR UPDATE and the seq/hash bump), not DELETE.
REVOKE DELETE, TRUNCATE ON "evidence_chain_head" FROM ctxflow_app;
--> statement-breakpoint
ALTER TABLE "evidence_chain_head" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_chain_head" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "head_select" ON "evidence_chain_head" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "head_insert" ON "evidence_chain_head" FOR INSERT
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "head_update" ON "evidence_chain_head" FOR UPDATE
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- The head cannot be set freely by the app role: it must start at 0 and may only move to the
-- seq and hash of the last event of its chain (appends insert events first, then bump the head).
CREATE FUNCTION evidence_chain_head_guard() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
AS $$
DECLARE
  last_seq bigint;
  last_hash text;
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.seq <> 0 OR NEW.hash IS NOT NULL THEN
      RAISE EXCEPTION 'evidence_chain_head: a new head must start at seq 0 with no hash';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.project_id, NEW.environment_id) IS DISTINCT FROM (OLD.tenant_id, OLD.project_id, OLD.environment_id) THEN
    RAISE EXCEPTION 'evidence_chain_head: the chain key cannot change';
  END IF;
  SELECT e.seq, e.hash INTO last_seq, last_hash
  FROM public.evidence_event e
  WHERE e.tenant_id = NEW.tenant_id AND e.project_id = NEW.project_id AND e.environment_id = NEW.environment_id
  ORDER BY e.seq DESC LIMIT 1;
  IF NEW.seq <= OLD.seq OR NEW.seq IS DISTINCT FROM last_seq OR NEW.hash IS DISTINCT FROM last_hash THEN
    RAISE EXCEPTION 'evidence_chain_head: head must move forward to the last event of the chain';
  END IF;
  RETURN NEW;
END
$$;
--> statement-breakpoint
CREATE TRIGGER "evidence_chain_head_guard" BEFORE INSERT OR UPDATE ON "evidence_chain_head"
  FOR EACH ROW EXECUTE FUNCTION evidence_chain_head_guard();
--> statement-breakpoint
-- Guard: fail the migration if any tenant table lacks enforced RLS or the app role can rewrite
-- evidence (a regenerated or edited migration must never silently drop these).
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND (c.relname LIKE 'evidence\_%' OR c.relname IN ('project', 'environment', 'api_key'))
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.evidence_event', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have UPDATE, DELETE or TRUNCATE on evidence_event';
  END IF;
END
$$;
