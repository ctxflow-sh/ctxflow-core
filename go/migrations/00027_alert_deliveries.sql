-- +goose Up
-- +goose StatementBegin
GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- The due deliveries of every tenant, ids only, oldest due first: the sender then works each one in its own project.
-- Deliveries of a deleted organization, project or environment are not due.
CREATE FUNCTION public.ctxflow_alert_due_deliveries(p_limit integer) RETURNS TABLE(id text, tenant_id text, project_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT d.id, d.tenant_id, d.project_id
  FROM public.alert_delivery d
  WHERE d.status = 'pending' AND d.next_attempt_at <= now()
    AND EXISTS (SELECT 1 FROM public.project p WHERE p.id = d.project_id AND p.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = d.tenant_id)
    AND NOT EXISTS (
      SELECT 1 FROM public.alert_episode a JOIN public.environment e ON e.id = a.environment_id
      WHERE a.id = d.episode_id AND e.deleted_at IS NOT NULL)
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
