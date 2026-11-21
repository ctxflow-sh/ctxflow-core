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
