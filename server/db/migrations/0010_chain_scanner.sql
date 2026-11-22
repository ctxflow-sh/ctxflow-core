-- Normalizer work across tenants (M06): the sweep lists the chains whose ledger head is ahead of
-- their cursor, and operators list the blocked ones, without walking every tenant and project
-- through RLS. Same pattern as ctxflow_resolve_api_key (0004): the owner is NOSUPERUSER, so a
-- SECURITY DEFINER function it owns would still obey FORCE RLS. The functions are owned by
-- ctxflow_chain_scanner instead: NOLOGIN, BYPASSRLS, SELECT on a few columns of three tables, and
-- they return chain keys and counters only (no content). Creating a BYPASSRLS role needs a
-- superuser, so the role is bootstrapped (docker/initdb/01-roles.sh, or ops).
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
GRANT SELECT (tenant_id, project_id, environment_id, last_seq, updated_at, attempts, last_error, failed_at, retry_at) ON "normalize_cursor" TO ctxflow_chain_scanner;
--> statement-breakpoint
GRANT SELECT (tenant_id, project_id, environment_id) ON "normalize_skipped" TO ctxflow_chain_scanner;
--> statement-breakpoint
-- Chains with ledger events after their cursor whose retry time has come (a failing chain waits
-- for its backoff), the least recently served first (cursor updated_at, never served first) so a
-- hot chain cannot starve the rest. At most p_limit rows.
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
  ORDER BY c.updated_at ASC NULLS FIRST, h.tenant_id, h.project_id, h.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
-- Chains that need attention: failing (attempts > 0) or with skipped events. lag = ledger head
-- minus cursor. last_error is an error name and Postgres code, never a message.
CREATE FUNCTION ctxflow_blocked_chains(p_limit integer)
RETURNS TABLE (
  tenant_id text, project_id text, environment_id text,
  attempts integer, last_error text, failed_at timestamptz, retry_at timestamptz,
  lag bigint, skipped bigint
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT c.tenant_id, c.project_id, c.environment_id,
         c.attempts, c.last_error, c.failed_at, c.retry_at,
         coalesce(h.seq, 0) - c.last_seq AS lag,
         coalesce(s.n, 0) AS skipped
  FROM public.normalize_cursor c
  LEFT JOIN public.evidence_chain_head h
    ON h.tenant_id = c.tenant_id AND h.project_id = c.project_id AND h.environment_id = c.environment_id
  LEFT JOIN (
    SELECT k.tenant_id, k.project_id, k.environment_id, count(*) AS n
    FROM public.normalize_skipped k
    GROUP BY k.tenant_id, k.project_id, k.environment_id
  ) s
    ON s.tenant_id = c.tenant_id AND s.project_id = c.project_id AND s.environment_id = c.environment_id
  WHERE c.attempts > 0 OR s.n > 0
  ORDER BY c.attempts DESC, c.failed_at DESC NULLS LAST, c.tenant_id, c.project_id, c.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
-- ACL first, owner after: once the function belongs to the scanner role, the owner role can no
-- longer REVOKE on it (the statement would be a silent no-op and PUBLIC would keep EXECUTE).
REVOKE ALL ON FUNCTION ctxflow_pending_chains(integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_pending_chains(integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_blocked_chains(integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_blocked_chains(integer) TO ctxflow_app;
--> statement-breakpoint
-- ALTER FUNCTION OWNER needs CREATE on the schema for the new owner: grant it only for this step.
GRANT CREATE ON SCHEMA public TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_pending_chains(integer) OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_blocked_chains(integer) OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_chain_scanner;
--> statement-breakpoint
-- Guard: PUBLIC must not execute these functions (the API key resolver of 0004 is fixed in 0011),
-- and the app role must.
DO $$
BEGIN
  IF has_function_privilege('public', 'public.ctxflow_pending_chains(integer)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_blocked_chains(integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'chain scanner functions are executable by PUBLIC';
  END IF;
  IF NOT (has_function_privilege('ctxflow_app', 'public.ctxflow_pending_chains(integer)', 'EXECUTE')
          AND has_function_privilege('ctxflow_app', 'public.ctxflow_blocked_chains(integer)', 'EXECUTE')) THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute the chain scanner functions';
  END IF;
END
$$;
