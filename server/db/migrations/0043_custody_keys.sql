-- Custody key ids (ADR-014, M13 T12): the ids (`ctxflow.custody.key_id`, 8 hex, not secret) of the
-- customer keys the producers of an environment declared, as `{ "<key id>": "<last seen>" }`. The
-- ingest writes a key id at most once an hour and prunes ids not seen for 30 days. More than one
-- recent id means keyed values that do not join. RLS and privileges are those of `environment`.
ALTER TABLE "environment" ADD COLUMN "custody_keys" jsonb DEFAULT '{}'::jsonb NOT NULL;--> statement-breakpoint
ALTER TABLE "environment" ADD CONSTRAINT "environment_custody_keys_ck" CHECK (jsonb_typeof("environment"."custody_keys") = 'object');
--> statement-breakpoint
DO $$
BEGIN
  IF NOT has_column_privilege('ctxflow_app', 'public.environment', 'custody_keys', 'UPDATE') THEN
    RAISE EXCEPTION 'environment: ctxflow_app must be able to update custody_keys';
  END IF;
END
$$;
