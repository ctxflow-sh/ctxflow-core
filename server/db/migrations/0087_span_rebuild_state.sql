ALTER TABLE "span_rebuild_cursor" ADD COLUMN "projection_tag" text;--> statement-breakpoint
ALTER TABLE "span_rebuild_cursor" ADD COLUMN "rebuild_seq" bigint;--> statement-breakpoint
ALTER TABLE "span_rebuild_cursor" DROP COLUMN "attempted_at";--> statement-breakpoint
-- Chains whose span projection needs `pnpm span:rebuild`, across tenants (the command runs as the app role,
-- which cannot see other tenants' rows). Same pattern as ctxflow_pending_chains (0010): a SECURITY DEFINER
-- function owned by ctxflow_chain_scanner, ACL first and owner after, returning chain keys only.
GRANT SELECT (tenant_id, project_id, environment_id, last_seq, projection_tag, rebuild_seq) ON "span_rebuild_cursor" TO ctxflow_chain_scanner;
--> statement-breakpoint
-- A chain with ledger events qualifies when it has no cursor, its `last_seq` is behind the head, a re-projection
-- is running (`rebuild_seq` not null), or its `projection_tag` is not p_tag (null counts as different). With
-- p_all every chain with ledger events qualifies. A chain in a normalizer backoff is included: only the
-- span tables are looked at. A soft-deleted environment is left out (the purge owns it). p_project and
-- p_environment, when not null, limit the chains. At most p_limit rows.
CREATE FUNCTION ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer)
RETURNS TABLE (tenant_id text, project_id text, environment_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT h.tenant_id, h.project_id, h.environment_id
  FROM public.evidence_chain_head h
  JOIN public.environment e
    ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id
  LEFT JOIN public.span_rebuild_cursor c
    ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
  WHERE h.seq > 0
    AND e.deleted_at IS NULL
    AND (p_project IS NULL OR h.project_id = p_project)
    AND (p_environment IS NULL OR h.environment_id = p_environment)
    AND (p_all
      OR c.tenant_id IS NULL
      OR c.last_seq < h.seq
      OR c.rebuild_seq IS NOT NULL
      OR c.projection_tag IS DISTINCT FROM p_tag)
  ORDER BY h.tenant_id, h.project_id, h.environment_id
  LIMIT p_limit
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_span_rebuild_chains(text, boolean, text, text, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_span_rebuild_chains(text, boolean, text, text, integer) TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_span_rebuild_chains(text, boolean, text, text, integer) OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_chain_scanner;
--> statement-breakpoint
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_proc p JOIN pg_roles r ON r.oid = p.proowner
    WHERE p.oid = 'public.ctxflow_span_rebuild_chains(text, boolean, text, text, integer)'::regprocedure
      AND r.rolname = 'ctxflow_chain_scanner' AND p.prosecdef
  ) THEN
    RAISE EXCEPTION 'ctxflow_span_rebuild_chains is missing, not SECURITY DEFINER or not owned by ctxflow_chain_scanner';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_span_rebuild_chains(text, boolean, text, text, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_span_rebuild_chains is executable by PUBLIC';
  END IF;
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_span_rebuild_chains(text, boolean, text, text, integer)', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_span_rebuild_chains';
  END IF;
  IF (SELECT count(*) FROM pg_class WHERE oid = 'public.span_rebuild_cursor'::regclass AND relrowsecurity AND relforcerowsecurity) <> 1 THEN
    RAISE EXCEPTION 'span_rebuild_cursor: row level security is not enabled and forced';
  END IF;
END
$$;
