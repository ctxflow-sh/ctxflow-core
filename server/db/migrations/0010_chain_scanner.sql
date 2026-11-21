-- Pending normalization work across tenants (M06): the sweep lists the chains whose ledger head is
-- ahead of their cursor without walking every tenant and project through RLS. Same pattern as
-- ctxflow_resolve_api_key (0004): the owner is NOSUPERUSER, so a SECURITY DEFINER function it owns
-- would still obey FORCE RLS. The function is owned by ctxflow_chain_scanner instead: NOLOGIN,
-- BYPASSRLS, SELECT on a few columns of two tables, and it returns chain keys only (no content).
-- Creating a BYPASSRLS role needs a superuser, so the role is bootstrapped (docker/initdb/01-roles.sh, or ops).
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ctxflow_chain_scanner' AND rolbypassrls AND NOT rolcanlogin) THEN
    RAISE EXCEPTION 'role ctxflow_chain_scanner (NOLOGIN BYPASSRLS) is missing: create it as a superuser and GRANT it to the owner, see README "Database roles"';
  END IF;
END
$$;
--> statement-breakpoint
GRANT SELECT (tenant_id, project_id, environment_id, seq) ON "evidence_chain_head" TO ctxflow_chain_scanner;
--> statement-breakpoint
GRANT SELECT (tenant_id, project_id, environment_id, last_seq, retry_at) ON "normalize_cursor" TO ctxflow_chain_scanner;
--> statement-breakpoint
-- Chains with ledger events after their cursor whose retry time has come (a failing chain waits
-- for its backoff). At most p_limit rows: a run that succeeds leaves the set and one that fails
-- goes into backoff, so the next call reaches the rest.
CREATE FUNCTION ctxflow_pending_chains(p_limit integer)
RETURNS TABLE (tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT h.tenant_id, h.project_id, h.environment_id
  FROM public.evidence_chain_head h
  LEFT JOIN public.normalize_cursor c
    ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
  WHERE h.seq > coalesce(c.last_seq, 0)
    AND (c.retry_at IS NULL OR c.retry_at <= now())
  ORDER BY h.tenant_id, h.project_id, h.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_pending_chains(integer) OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_pending_chains(integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_chains(integer) TO ctxflow_app;
