-- Fixes the ACL of ctxflow_resolve_api_key (0004). 0004 ran ALTER FUNCTION ... OWNER before
-- REVOKE/GRANT, so both statements ran as a role that no longer owned the function: PostgreSQL
-- only warned, PUBLIC kept EXECUTE and ctxflow_app got no explicit grant. Only the owner of the
-- function (ctxflow_key_resolver) can change its ACL: the migration role is a member with
-- SET TRUE (docker/initdb/01-roles.sh) and switches to it for these statements.
SET LOCAL ROLE ctxflow_key_resolver;
--> statement-breakpoint
REVOKE ALL ON FUNCTION public.ctxflow_resolve_api_key(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION public.ctxflow_resolve_api_key(text) TO ctxflow_app;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
-- Guard: no SECURITY DEFINER function of the schema may be executable by PUBLIC.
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
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_resolve_api_key(text)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_resolve_api_key';
  END IF;
END
$$;
