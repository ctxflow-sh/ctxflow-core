-- License of the instance. `instance` is one row per database (the deployment id, the highest clock
-- reading seen, and the lease on license server calls); `instance_license` is the cert as received and
-- its renewal token; `license_iat_seen` keeps the highest `iat` accepted per license. None is a tenant
-- table, so there is no RLS; the first two are one-row tables (the `singleton` key), which is what makes
-- `insert ... on conflict do nothing` create the id exactly once.
-- The app role gets its DML from the default privileges of 0002; the guard below checks it.
CREATE TABLE "instance" (
	"singleton" boolean PRIMARY KEY DEFAULT true NOT NULL,
	"id" text NOT NULL,
	"max_seen_now" bigint DEFAULT 0 NOT NULL,
	"lock_until" timestamp with time zone,
	"lock_owner" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "instance_singleton_ck" CHECK ("instance"."singleton")
);
--> statement-breakpoint
CREATE TABLE "instance_license" (
	"singleton" boolean PRIMARY KEY DEFAULT true NOT NULL,
	"cert_raw" text NOT NULL,
	"license_id" text NOT NULL,
	"iat" bigint NOT NULL,
	"renewal_token" text,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "instance_license_singleton_ck" CHECK ("instance_license"."singleton")
);
--> statement-breakpoint
CREATE TABLE "license_iat_seen" (
	"license_id" text PRIMARY KEY NOT NULL,
	"max_iat" bigint NOT NULL
);
--> statement-breakpoint
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('instance', 'instance_license', 'license_iat_seen')
    AND NOT (has_table_privilege('ctxflow_app', c.oid, 'SELECT')
             AND has_table_privilege('ctxflow_app', c.oid, 'INSERT')
             AND has_table_privilege('ctxflow_app', c.oid, 'UPDATE')
             AND has_table_privilege('ctxflow_app', c.oid, 'DELETE'));
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'ctxflow_app lacks DML privileges on: %', bad;
  END IF;
END
$$;
