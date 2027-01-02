-- +goose Up
-- +goose StatementBegin
GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- The due deliveries of every tenant, ids only, oldest due first: the sender then works each one in its own project.
-- `gone` says why a delivery must not be sent, '' when it may: the sender closes those, so that they leave the index of
-- the pending ones. The checks are scalar subqueries of the output, which the planner can turn neither into a join nor
-- into a hash of a whole table: the read stops at the limit and they look up only the rows it returns. JIT costs more
-- than this read.
CREATE FUNCTION public.ctxflow_alert_due_deliveries(p_limit integer)
    RETURNS TABLE(id text, tenant_id text, project_id text, gone text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    SET jit TO off
    AS $$
  SELECT d.id, d.tenant_id, d.project_id,
    CASE
      WHEN (SELECT true FROM public.organization_deletion o WHERE o.tenant_id = d.tenant_id) THEN 'organization deleted'
      WHEN coalesce((SELECT p.deleted_at IS NOT NULL FROM public.project p WHERE p.id = d.project_id), true) THEN 'project deleted'
      WHEN (SELECT e.deleted_at IS NOT NULL FROM public.alert_episode a JOIN public.environment e ON e.id = a.environment_id
            WHERE a.id = d.episode_id) THEN 'environment deleted'
      ELSE ''
    END
  FROM public.alert_delivery d
  WHERE d.status = 'pending' AND d.next_attempt_at <= now()
  ORDER BY d.next_attempt_at
  LIMIT least(greatest(p_limit, 1), 1000)
$$;

REVOKE ALL ON FUNCTION public.ctxflow_alert_due_deliveries(integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_alert_due_deliveries(integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_alert_due_deliveries(integer) OWNER TO ctxflow_purger;

REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP FUNCTION public.ctxflow_alert_due_deliveries(integer);
-- +goose StatementEnd
