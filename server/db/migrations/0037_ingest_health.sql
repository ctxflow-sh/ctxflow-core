-- Ingest health (M09 T4): the time of the newest event of the ledger across all tenants, for the
-- health endpoint of a deployment (an external uptime monitor). The app role cannot read across
-- tenants (RLS), so this is a SECURITY DEFINER function owned by ctxflow_chain_scanner (BYPASSRLS),
-- like ctxflow_pending_chains (0010). It returns one timestamp, never a key or content.
-- `id` is an identity column, so the newest row is the last entry of the primary key index: O(1),
-- no index on received_at needed.
GRANT SELECT (id, received_at) ON "evidence_event" TO ctxflow_chain_scanner;
--> statement-breakpoint
CREATE FUNCTION ctxflow_last_ingest()
RETURNS timestamptz
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT e.received_at FROM public.evidence_event e ORDER BY e.id DESC LIMIT 1
$$;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_last_ingest() FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_last_ingest() TO ctxflow_app;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_chain_scanner;
--> statement-breakpoint
ALTER FUNCTION ctxflow_last_ingest() OWNER TO ctxflow_chain_scanner;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_chain_scanner;
--> statement-breakpoint
DO $$
BEGIN
  IF has_function_privilege('public', 'public.ctxflow_last_ingest()', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_last_ingest is executable by PUBLIC';
  END IF;
  IF NOT has_function_privilege('ctxflow_app', 'public.ctxflow_last_ingest()', 'EXECUTE') THEN
    RAISE EXCEPTION 'ctxflow_app cannot execute ctxflow_last_ingest';
  END IF;
END
$$;
