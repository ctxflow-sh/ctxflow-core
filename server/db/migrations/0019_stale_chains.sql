-- Chains normalized by other adapter versions (M07): the sweep must also pick up an idle chain
-- whose derived rows were written by code that has changed, so the runner can reset and replay it.
-- Same pattern as ctxflow_pending_chains (0010): a SECURITY DEFINER function owned by
-- ctxflow_chain_scanner, ACL first and owner after, returning chain keys only.
GRANT SELECT (adapter_tag) ON "normalize_cursor" TO ctxflow_chain_scanner;
--> statement-breakpoint
-- Chains with normalized events (last_seq > 0) whose adapter tag differs from p_tag (null counts
-- as different) and whose retry time has come, the least recently served first. At most p_limit.
CREATE FUNCTION ctxflow_stale_chains(p_tag text, p_limit integer)
RETURNS TABLE (tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT c.tenant_id, c.project_id, c.environment_id
  FROM public.normalize_cursor c
  WHERE c.last_seq > 0
    AND c.adapter_tag IS DISTINCT FROM p_tag
    AND (c.retry_at IS NULL OR c.retry_at <= now())
  ORDER BY c.updated_at ASC, c.tenant_id, c.project_id, c.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_stale_chains(text, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_stale_chains(text, integer) TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_stale_chains(text, integer) OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_chain_scanner;
--> statement-breakpoint
DO $$
BEGIN
  IF has_function_privilege('public', 'public.ctxflow_stale_chains(text, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_stale_chains is executable by PUBLIC';
  END IF;
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_stale_chains(text, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_stale_chains';
  END IF;
END
$$;
