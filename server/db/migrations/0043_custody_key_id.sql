-- Custody key ids (ADR-014, M13 T12): the id (`ctxflow.custody.key_id`, 8 hex, not secret) of the
-- customer key the SDK last declared, apart for the agent and for the ingestion (a process that
-- sends `ingest.*` spans). Two different ids in one environment mean keyed values that do not join.
-- Null until a producer declares one. RLS and privileges are those of `environment`.
ALTER TABLE "environment" ADD COLUMN "custody_key_id_agent" text;--> statement-breakpoint
ALTER TABLE "environment" ADD COLUMN "custody_key_id_ingestion" text;--> statement-breakpoint
ALTER TABLE "environment" ADD CONSTRAINT "environment_custody_key_id_ck" CHECK ("environment"."custody_key_id_agent" ~ '^[0-9a-f]{8}$' and "environment"."custody_key_id_ingestion" ~ '^[0-9a-f]{8}$');
--> statement-breakpoint
DO $$
BEGIN
  IF NOT (has_column_privilege('ctxflow_app', 'public.environment', 'custody_key_id_agent', 'UPDATE')
          AND has_column_privilege('ctxflow_app', 'public.environment', 'custody_key_id_ingestion', 'UPDATE')) THEN
    RAISE EXCEPTION 'environment: ctxflow_app must be able to update the custody key ids';
  END IF;
END
$$;
