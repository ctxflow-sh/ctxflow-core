-- Ignored attributes (ADR-015, M13 T14): the attributes the ingest of an environment left out
-- instead of rejecting the request (an unknown `ctxflow.*` key, or over a limit), as
-- `{ "writtenAt": "<ISO>", "days": { "<YYYY-MM-DD>": { "<reason>": { "count": n, "keys": { "<key>": n } } } } }`.
-- Only the last 7 days and the 20 most frequent keys per day and reason are kept; the ingest writes
-- it at most once a minute. Key names only, never values. RLS and privileges are those of `environment`.
ALTER TABLE "environment" ADD COLUMN "ignored_attributes" jsonb DEFAULT '{}'::jsonb NOT NULL;--> statement-breakpoint
ALTER TABLE "environment" ADD CONSTRAINT "environment_ignored_attributes_ck" CHECK (jsonb_typeof("environment"."ignored_attributes") = 'object');
--> statement-breakpoint
DO $$
BEGIN
  IF NOT has_column_privilege('ctxflow_app', 'public.environment', 'ignored_attributes', 'UPDATE') THEN
    RAISE EXCEPTION 'environment: ctxflow_app must be able to update ignored_attributes';
  END IF;
END
$$;
