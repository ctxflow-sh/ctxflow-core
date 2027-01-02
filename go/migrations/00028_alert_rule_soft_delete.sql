-- +goose Up
-- +goose StatementBegin
-- A deleted alert rule is only marked, so that its episodes stay in the history. Every read of the rules leaves the
-- marked ones out; the list of episodes is the one that still names them.
ALTER TABLE public.alert_rule ADD COLUMN deleted_at timestamp with time zone;

ALTER TABLE public.alert_episode DROP CONSTRAINT alert_episode_end_reason_ck;
ALTER TABLE public.alert_episode ADD CONSTRAINT alert_episode_end_reason_ck CHECK ((end_reason = ANY (ARRAY['resolved'::text, 'disabled'::text, 'edited'::text, 'deleted'::text])));

-- A new rule can take the name of a deleted one.
DROP INDEX public.alert_rule_name_uq;
CREATE UNIQUE INDEX alert_rule_name_uq ON public.alert_rule USING btree (tenant_id, project_id, environment_id, lower(name)) WHERE (deleted_at IS NULL);

-- Each function is replaced as its owner, which needs CREATE on the schema for it.
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
SET LOCAL ROLE ctxflow_purger;

CREATE OR REPLACE FUNCTION public.ctxflow_alert_due_rules(p_limit integer) RETURNS TABLE(id text, tenant_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT r.id, r.tenant_id, r.environment_id
  FROM public.alert_rule r
  WHERE r.enabled AND r.deleted_at IS NULL AND r.next_eval_at <= now()
    AND EXISTS (SELECT 1 FROM public.environment e WHERE e.id = r.environment_id AND e.deleted_at IS NULL)
    AND EXISTS (SELECT 1 FROM public.project p WHERE p.id = r.project_id AND p.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM public.organization_deletion d WHERE d.tenant_id = r.tenant_id)
  ORDER BY r.next_eval_at
  LIMIT least(greatest(p_limit, 1), 1000)
$$;

CREATE OR REPLACE FUNCTION public.ctxflow_alert_rule_count() RETURNS bigint
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT count(*) FROM public.alert_rule r WHERE r.tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)
    AND r.deleted_at IS NULL
$$;

-- Deletes up to p_limit rows that ended more than p_days days ago: closed episodes (their deliveries go with them),
-- finished deliveries and the rules deleted that long ago with no episode left. Returns how many it deleted itself.
CREATE OR REPLACE FUNCTION public.ctxflow_alert_purge(p_limit integer, p_days integer) RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_limit bigint := least(greatest(p_limit, 1), 1000);
  v_total bigint := 0;
  v_n bigint;
BEGIN
  IF (p_days >= 1) IS NOT TRUE THEN
    RAISE EXCEPTION 'ctxflow_alert_purge: the days kept are at least 1';
  END IF;
  DELETE FROM public.alert_episode x
  WHERE x.id IN (
    SELECT e.id FROM public.alert_episode e
    WHERE e.ended_at IS NOT NULL AND e.ended_at < now() - make_interval(days => p_days)
    ORDER BY e.ended_at
    LIMIT v_limit);
  GET DIAGNOSTICS v_n = ROW_COUNT;
  v_total := v_total + v_n;
  IF v_total < v_limit THEN
    DELETE FROM public.alert_delivery x
    WHERE x.id IN (
      SELECT d.id FROM public.alert_delivery d
      WHERE d.status <> 'pending' AND d.created_at < now() - make_interval(days => p_days)
      ORDER BY d.created_at
      LIMIT v_limit - v_total);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    v_total := v_total + v_n;
  END IF;
  IF v_total < v_limit THEN
    DELETE FROM public.alert_rule x
    WHERE x.id IN (
      SELECT r.id FROM public.alert_rule r
      WHERE r.deleted_at < now() - make_interval(days => p_days)
        AND NOT EXISTS (SELECT 1 FROM public.alert_episode e WHERE e.rule_id = r.id)
      LIMIT v_limit - v_total);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    v_total := v_total + v_n;
  END IF;
  RETURN v_total;
END
$$;

RESET ROLE;
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- The schema before this file has no mark: the marked rules go, with their episodes. The row policy would hide them
-- from the owner of the table, which runs the migrations.
ALTER TABLE public.alert_rule NO FORCE ROW LEVEL SECURITY;
DELETE FROM public.alert_rule WHERE deleted_at IS NOT NULL;
ALTER TABLE public.alert_rule FORCE ROW LEVEL SECURITY;

-- Each function is replaced as its owner, which needs CREATE on the schema for it.
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
SET LOCAL ROLE ctxflow_purger;

CREATE OR REPLACE FUNCTION public.ctxflow_alert_due_rules(p_limit integer) RETURNS TABLE(id text, tenant_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT r.id, r.tenant_id, r.environment_id
  FROM public.alert_rule r
  WHERE r.enabled AND r.next_eval_at <= now()
    AND EXISTS (SELECT 1 FROM public.environment e WHERE e.id = r.environment_id AND e.deleted_at IS NULL)
    AND EXISTS (SELECT 1 FROM public.project p WHERE p.id = r.project_id AND p.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM public.organization_deletion d WHERE d.tenant_id = r.tenant_id)
  ORDER BY r.next_eval_at
  LIMIT least(greatest(p_limit, 1), 1000)
$$;

CREATE OR REPLACE FUNCTION public.ctxflow_alert_rule_count() RETURNS bigint
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT count(*) FROM public.alert_rule r WHERE r.tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)
$$;

CREATE OR REPLACE FUNCTION public.ctxflow_alert_purge(p_limit integer, p_days integer) RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_limit bigint := least(greatest(p_limit, 1), 1000);
  v_total bigint := 0;
  v_n bigint;
BEGIN
  IF (p_days >= 1) IS NOT TRUE THEN
    RAISE EXCEPTION 'ctxflow_alert_purge: the days kept are at least 1';
  END IF;
  DELETE FROM public.alert_episode x
  WHERE x.id IN (
    SELECT e.id FROM public.alert_episode e
    WHERE e.ended_at IS NOT NULL AND e.ended_at < now() - make_interval(days => p_days)
    ORDER BY e.ended_at
    LIMIT v_limit);
  GET DIAGNOSTICS v_n = ROW_COUNT;
  v_total := v_total + v_n;
  IF v_total < v_limit THEN
    DELETE FROM public.alert_delivery x
    WHERE x.id IN (
      SELECT d.id FROM public.alert_delivery d
      WHERE d.status <> 'pending' AND d.created_at < now() - make_interval(days => p_days)
      ORDER BY d.created_at
      LIMIT v_limit - v_total);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    v_total := v_total + v_n;
  END IF;
  RETURN v_total;
END
$$;

RESET ROLE;
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;

DROP INDEX public.alert_rule_name_uq;
CREATE UNIQUE INDEX alert_rule_name_uq ON public.alert_rule USING btree (tenant_id, project_id, environment_id, lower(name));

ALTER TABLE public.alert_episode DROP CONSTRAINT alert_episode_end_reason_ck;
ALTER TABLE public.alert_episode ADD CONSTRAINT alert_episode_end_reason_ck CHECK ((end_reason = ANY (ARRAY['resolved'::text, 'disabled'::text, 'edited'::text])));

-- migration-check: allow destructive -- the down drops only what the up added
ALTER TABLE public.alert_rule DROP COLUMN deleted_at;
-- +goose StatementEnd
