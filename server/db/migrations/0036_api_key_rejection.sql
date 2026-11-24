-- Visible 401s (M09 T3): the last time and reason an ingestion request was rejected for a key the
-- core can attribute. A request with a revoked key (its hash matches) or with a known prefix and a
-- wrong secret is attributable; an unknown key is not, and leaves no trace.
ALTER TABLE "api_key" ADD COLUMN "last_rejected_at" timestamp with time zone;
--> statement-breakpoint
ALTER TABLE "api_key" ADD COLUMN "last_rejection_reason" text;
--> statement-breakpoint
ALTER TABLE "api_key" ADD CONSTRAINT "api_key_last_rejection_reason_check"
  CHECK ("last_rejection_reason" IS NULL OR "last_rejection_reason" IN ('revoked', 'wrong_secret'));
--> statement-breakpoint
CREATE INDEX "api_key_prefix_idx" ON "api_key" USING btree ("prefix");
--> statement-breakpoint
-- The write runs before the tenant is known and for an unauthenticated caller, so, like the
-- lookup (0004), it is a SECURITY DEFINER function owned by ctxflow_key_resolver (BYPASSRLS). It
-- can only UPDATE the two new columns of rows that already exist, and at most once a minute per
-- key (a flood changes nothing after the first write). It never inserts and never reads back.
GRANT SELECT (prefix, last_rejected_at) ON "api_key" TO ctxflow_key_resolver;
--> statement-breakpoint
GRANT UPDATE (last_rejected_at, last_rejection_reason) ON "api_key" TO ctxflow_key_resolver;
--> statement-breakpoint
CREATE FUNCTION ctxflow_record_api_key_rejection(p_hash text, p_prefix text)
RETURNS void
LANGUAGE sql
VOLATILE
SECURITY DEFINER
SET search_path = ''
AS $$
  UPDATE public.api_key k
  SET last_rejected_at = now(),
      last_rejection_reason = CASE WHEN k.hash = p_hash THEN 'revoked' ELSE 'wrong_secret' END
  WHERE ((k.hash = p_hash AND k.revoked_at IS NOT NULL)
         -- a prefix is attributable only when it names exactly one key: never mark other tenants' rows
         OR (k.hash <> p_hash AND k.prefix = p_prefix
             AND (SELECT count(*) FROM public.api_key o WHERE o.prefix = p_prefix) = 1))
    AND (k.last_rejected_at IS NULL OR k.last_rejected_at < now() - interval '1 minute')
$$;
--> statement-breakpoint
-- ACL before the owner change (see 0011): afterwards REVOKE/GRANT would run as a role that no
-- longer owns the function.
REVOKE ALL ON FUNCTION ctxflow_record_api_key_rejection(text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_record_api_key_rejection(text, text) TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_key_resolver;
--> statement-breakpoint
ALTER FUNCTION ctxflow_record_api_key_rejection(text, text) OWNER TO ctxflow_key_resolver;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_key_resolver;
--> statement-breakpoint
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(p.oid::regprocedure::text, ', ') INTO bad
  FROM pg_proc p
  WHERE p.pronamespace = 'public'::regnamespace AND p.prosecdef
    AND has_function_privilege('public', p.oid, 'EXECUTE');
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'SECURITY DEFINER functions executable by PUBLIC: %', bad;
  END IF;
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_record_api_key_rejection(text, text)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_record_api_key_rejection';
  END IF;
END
$$;
