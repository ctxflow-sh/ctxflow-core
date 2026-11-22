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
-- S1-S6 are now the sum of `signal_contribution` rows and write no evidence_link. Rows written by the
-- previous derivation have no contributions and their links are stale: drop both (S7 keeps its
-- own). Reset the chains to rebuild them (README, Normalization).
DELETE FROM "evidence_link" l USING "environment_signal" es
  WHERE l.entity_kind = 'environment_signal' AND l.entity_id = es.id
    AND es.signal IN ('S1', 'S2', 'S3', 'S4', 'S5', 'S6');
--> statement-breakpoint
DELETE FROM "environment_signal" WHERE signal IN ('S1', 'S2', 'S3', 'S4', 'S5', 'S6');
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
  WHERE n.nspname = 'public' AND c.relkind = 'r' AND c.relname = 'signal_contribution'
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
