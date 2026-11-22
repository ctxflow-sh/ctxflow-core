CREATE TABLE "signal_contribution" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"signal" text NOT NULL,
	"trace_id" text NOT NULL,
	"n_support" bigint NOT NULL,
	"cov_num" bigint NOT NULL,
	"cov_den" bigint NOT NULL,
	"first_seen" timestamp with time zone,
	"last_seen" timestamp with time zone,
	"first_seq" bigint,
	"last_seq" bigint,
	"evidence_count" bigint NOT NULL,
	CONSTRAINT "signal_contribution_pk" PRIMARY KEY("tenant_id","project_id","environment_id","signal","trace_id"),
	CONSTRAINT "signal_contribution_signal_ck" CHECK ("signal_contribution"."signal" in ('S1', 'S2', 'S3', 'S4', 'S5', 'S6'))
);
--> statement-breakpoint
ALTER TABLE "environment_signal" ALTER COLUMN "first_seen" DROP NOT NULL;--> statement-breakpoint
ALTER TABLE "environment_signal" ALTER COLUMN "last_seen" DROP NOT NULL;--> statement-breakpoint
ALTER TABLE "environment_signal" ADD COLUMN "coverage_num" bigint;--> statement-breakpoint
ALTER TABLE "environment_signal" ADD COLUMN "coverage_den" bigint;--> statement-breakpoint
ALTER TABLE "turn" ADD COLUMN "principal_id" bigint;--> statement-breakpoint
ALTER TABLE "signal_contribution" ADD CONSTRAINT "signal_contribution_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "signal_contribution_first_seen_idx" ON "signal_contribution" USING btree ("tenant_id","project_id","environment_id","signal","first_seen") WHERE "signal_contribution"."first_seen" is not null;--> statement-breakpoint
CREATE INDEX "signal_contribution_last_seen_idx" ON "signal_contribution" USING btree ("tenant_id","project_id","environment_id","signal","last_seen") WHERE "signal_contribution"."last_seen" is not null;--> statement-breakpoint
CREATE INDEX "signal_contribution_first_seq_idx" ON "signal_contribution" USING btree ("tenant_id","project_id","environment_id","signal","first_seq") WHERE "signal_contribution"."n_support" > 0;--> statement-breakpoint
CREATE INDEX "signal_contribution_last_seq_idx" ON "signal_contribution" USING btree ("tenant_id","project_id","environment_id","signal","last_seq") WHERE "signal_contribution"."n_support" > 0;--> statement-breakpoint
ALTER TABLE "turn" ADD CONSTRAINT "turn_principal_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","principal_id") REFERENCES "public"."principal"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "environment_signal" DROP COLUMN "coverage";--> statement-breakpoint
ALTER TABLE "environment_signal" ADD CONSTRAINT "environment_signal_coverage_ck" CHECK (("environment_signal"."coverage_num" is null and "environment_signal"."coverage_den" is null) or ("environment_signal"."coverage_num" is not null and "environment_signal"."coverage_den" is not null and "environment_signal"."coverage_num" >= 0 and "environment_signal"."coverage_num" <= "environment_signal"."coverage_den" and "environment_signal"."coverage_den" > 0));

--> statement-breakpoint
-- Full normalization reset, for every environment. The adapter versions changed (T6, T7), S1-S6 are
-- now the sum of `signal_contribution` rows and write no evidence_link, so everything derived is
-- rebuilt by the sweep from the ledger. The migration runs as the table owner, which is subject to
-- the FORCEd policies and has no `app.tenant_id` here: a plain DELETE would match no row. So FORCE
-- is lifted on the derived tables (the owner then bypasses RLS) and set again before the guard,
-- all in the migration transaction (ALTER TABLE takes ACCESS EXCLUSIVE: no session sees it open).
ALTER TABLE "context_item" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "tool_call" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "turn" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "conversation" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "principal" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "agent" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "environment_signal" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_link" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "normalize_skipped" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "normalize_cursor" NO FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
DELETE FROM "context_item";
--> statement-breakpoint
DELETE FROM "tool_call";
--> statement-breakpoint
DELETE FROM "turn";
--> statement-breakpoint
DELETE FROM "conversation";
--> statement-breakpoint
DELETE FROM "environment_signal";
--> statement-breakpoint
DELETE FROM "principal";
--> statement-breakpoint
DELETE FROM "agent";
--> statement-breakpoint
DELETE FROM "evidence_link";
--> statement-breakpoint
DELETE FROM "normalize_skipped";
--> statement-breakpoint
UPDATE "normalize_cursor" SET last_seq = 0, attempts = 0, last_error = NULL, failed_at = NULL, retry_at = NULL;
--> statement-breakpoint
ALTER TABLE "normalize_cursor" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "normalize_skipped" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "evidence_link" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "environment_signal" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "agent" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "principal" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "conversation" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "turn" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "tool_call" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "context_item" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "signal_contribution" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "signal_contribution" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "tenant_project_isolation" ON "signal_contribution"
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  )
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- Guard: fail the migration if the table lacks enforced RLS, or the app role cannot write it.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname IN ('agent', 'principal', 'conversation', 'turn', 'tool_call', 'context_item',
      'environment_signal', 'signal_contribution', 'evidence_link', 'normalize_cursor', 'normalize_skipped')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname = 'signal_contribution'
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
