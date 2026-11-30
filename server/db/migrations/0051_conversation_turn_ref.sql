-- Stable refs for URLs (UX phase 5, task 5.5a). The ids of conversation and turn are new after a
-- replay (the normalizer deletes the derived rows and derives them again), so a saved link broke.
-- `ref` is derived from the natural key and is the same after a replay:
--   conversation.ref = base64url(sha256(environment_id || 0x00 || conversation_key)) cut to the
--                      first 16 bytes (22 characters, no padding, no salt), every string as UTF-8
--   turn.ref         = trace_id || '-' || root_span_id
-- The formula is a contract (server/utils/ref.ts `stableRef` computes the same value in TS; the
-- normalizer sets it in both upserts). The backfill below needs no replay. FORCE ROW LEVEL
-- SECURITY is lifted for the backfill only (the owner runs this migration, no tenant is set) and
-- put back in the same transaction. Expand/contract note: the code of the previous release does
-- not set `ref`, so its normalizer inserts fail (NOT NULL) and retry with backoff until the new
-- release runs; ingest is not affected (it writes the ledger).
ALTER TABLE "conversation" ADD COLUMN "ref" text;--> statement-breakpoint
ALTER TABLE "turn" ADD COLUMN "ref" text;--> statement-breakpoint
ALTER TABLE "conversation" NO FORCE ROW LEVEL SECURITY;--> statement-breakpoint
ALTER TABLE "turn" NO FORCE ROW LEVEL SECURITY;--> statement-breakpoint
UPDATE "conversation" SET "ref" = translate(
  encode(
    substring(
      sha256(convert_to("environment_id", 'UTF8') || decode('00', 'hex') || convert_to("conversation_key", 'UTF8'))
      from 1 for 16
    ),
    'base64'
  ),
  '+/=', '-_'
);--> statement-breakpoint
UPDATE "turn" SET "ref" = "trace_id" || '-' || "root_span_id";--> statement-breakpoint
ALTER TABLE "conversation" FORCE ROW LEVEL SECURITY;--> statement-breakpoint
ALTER TABLE "turn" FORCE ROW LEVEL SECURITY;--> statement-breakpoint
-- Guard: the migration fails if row level security is not enforced on both tables.
DO $$
DECLARE
  t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['conversation', 'turn'] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                   WHERE n.nspname = 'public' AND c.relname = t AND c.relrowsecurity AND c.relforcerowsecurity) THEN
      RAISE EXCEPTION '%: row level security is not enforced', t;
    END IF;
  END LOOP;
END $$;--> statement-breakpoint
ALTER TABLE "conversation" ALTER COLUMN "ref" SET NOT NULL;--> statement-breakpoint
ALTER TABLE "turn" ALTER COLUMN "ref" SET NOT NULL;--> statement-breakpoint
CREATE UNIQUE INDEX "conversation_ref_uq" ON "conversation" USING btree ("tenant_id","project_id","environment_id","ref");--> statement-breakpoint
CREATE UNIQUE INDEX "turn_ref_uq" ON "turn" USING btree ("tenant_id","project_id","environment_id","ref");
