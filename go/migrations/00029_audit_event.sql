-- +goose Up
-- +goose StatementBegin
-- Audit trail: who changed what in an organization and its projects. project_id and environment_id have no foreign key:
-- the trail outlives a deleted project. Append-only: the app role reads and inserts, only the purger deletes.
CREATE TABLE public.audit_event (
    id             text NOT NULL,
    tenant_id      text NOT NULL,
    project_id     text,
    environment_id text,
    occurred_at    timestamp with time zone DEFAULT now() NOT NULL,
    actor_kind     text NOT NULL,
    actor_id       text,
    actor_label    text NOT NULL,
    action         text NOT NULL,
    target_type    text NOT NULL,
    target_id      text NOT NULL,
    target_label   text,
    changes        jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT audit_event_pkey PRIMARY KEY (id),
    CONSTRAINT audit_event_actor_kind_ck CHECK ((actor_kind = ANY (ARRAY['user'::text, 'service_key'::text, 'system'::text]))),
    CONSTRAINT audit_event_tenant_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE
);
CREATE INDEX audit_event_tenant_time_idx ON public.audit_event USING btree (tenant_id, occurred_at DESC, id);
CREATE INDEX audit_event_actor_idx ON public.audit_event USING btree (tenant_id, actor_id, occurred_at DESC);
CREATE INDEX audit_event_target_idx ON public.audit_event USING btree (tenant_id, target_type, target_id, occurred_at DESC);

ALTER TABLE ONLY public.audit_event FORCE ROW LEVEL SECURITY;
ALTER TABLE public.audit_event ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON public.audit_event USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text))) WITH CHECK ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

REVOKE UPDATE, DELETE ON TABLE public.audit_event FROM ctxflow_app;
GRANT SELECT, DELETE ON TABLE public.audit_event TO ctxflow_purger;

-- The purger deletes (retention). The cascade of the purge of an organization runs as the owner of the table, after the
-- organization row is gone.
CREATE FUNCTION public.ctxflow_audit_event_guard() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO ''
    AS $$
BEGIN
  IF TG_OP = 'DELETE' AND (current_user = 'ctxflow_purger'
      OR NOT EXISTS (SELECT 1 FROM public.organization o WHERE o.id = OLD.tenant_id)) THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'audit_event is append-only' USING ERRCODE = 'insufficient_privilege';
END
$$;
REVOKE ALL ON FUNCTION public.ctxflow_audit_event_guard() FROM PUBLIC;
CREATE TRIGGER audit_event_guard BEFORE DELETE OR UPDATE ON public.audit_event FOR EACH ROW EXECUTE FUNCTION public.ctxflow_audit_event_guard();

GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- The next organization with a trail after p_after, by id: the retention job walks them one at a time.
CREATE FUNCTION public.ctxflow_audit_next_tenant(p_after text) RETURNS text
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT a.tenant_id FROM public.audit_event a WHERE a.tenant_id > p_after ORDER BY a.tenant_id LIMIT 1
$$;

-- Deletes up to p_limit rows of one organization that are older than p_days days, oldest first. Whatever the caller
-- asks, the last 7 days stay: the app role cannot use this to erase a recent trail.
CREATE FUNCTION public.ctxflow_audit_purge(p_tenant text, p_days integer, p_limit integer) RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_n bigint;
BEGIN
  IF (p_days >= 1) IS NOT TRUE THEN
    RAISE EXCEPTION 'ctxflow_audit_purge: the days kept are at least 1';
  END IF;
  DELETE FROM public.audit_event x
  WHERE x.id IN (
    SELECT a.id FROM public.audit_event a
    WHERE a.tenant_id = p_tenant AND a.occurred_at < now() - make_interval(days => greatest(p_days, 7))
    ORDER BY a.occurred_at
    LIMIT least(greatest(p_limit, 1), 1000));
  GET DIAGNOSTICS v_n = ROW_COUNT;
  RETURN v_n;
END
$$;

REVOKE ALL ON FUNCTION public.ctxflow_audit_next_tenant(text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_audit_next_tenant(text) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_audit_next_tenant(text) OWNER TO ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_audit_purge(text, integer, integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_audit_purge(text, integer, integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_audit_purge(text, integer, integer) OWNER TO ctxflow_purger;

REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP FUNCTION public.ctxflow_audit_purge(text, integer, integer);
DROP FUNCTION public.ctxflow_audit_next_tenant(text);
-- migration-check: allow destructive -- the down of the audit trail drops only what the up created
DROP TABLE public.audit_event;
DROP FUNCTION public.ctxflow_audit_event_guard();
-- +goose StatementEnd
