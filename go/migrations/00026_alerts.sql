-- +goose Up
-- +goose StatementBegin
-- Alerts: rules on one metric of one environment, the episodes of a rule (from the breach to the resolution), the
-- notification channels of a project and the outbox of what is sent to them. Channels and deliveries are not written yet.
CREATE TABLE public.alert_channel (
    id             text NOT NULL,
    tenant_id      text NOT NULL,
    project_id     text NOT NULL,
    name           text NOT NULL,
    type           text NOT NULL,
    recipients     text[] DEFAULT '{}'::text[] NOT NULL,
    target_sealed  text,
    target_hint    text DEFAULT ''::text NOT NULL,
    signing_sealed text,
    created_by     text,
    created_at     timestamp with time zone DEFAULT now() NOT NULL,
    updated_at     timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_channel_pkey PRIMARY KEY (id),
    CONSTRAINT alert_channel_scope_id_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT alert_channel_type_ck CHECK ((type = ANY (ARRAY['email'::text, 'slack'::text, 'webhook'::text]))),
    CONSTRAINT alert_channel_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX alert_channel_name_uq ON public.alert_channel USING btree (tenant_id, project_id, lower(name));

-- The columns after silenced_until are written by the evaluator only.
CREATE TABLE public.alert_rule (
    id                text NOT NULL,
    tenant_id         text NOT NULL,
    project_id        text NOT NULL,
    environment_id    text NOT NULL,
    name              text NOT NULL,
    metric            text NOT NULL,
    stat              text NOT NULL,
    filter            jsonb DEFAULT '{}'::jsonb NOT NULL,
    comparator        text NOT NULL,
    threshold         double precision NOT NULL,
    window_seconds    integer NOT NULL,
    min_samples       integer DEFAULT 10 NOT NULL,
    severity          text NOT NULL,
    repeat_seconds    integer,
    enabled           boolean DEFAULT true NOT NULL,
    silenced_until    timestamp with time zone,
    next_eval_at      timestamp with time zone DEFAULT now() NOT NULL,
    last_evaluated_at timestamp with time zone,
    last_outcome      text,
    last_value        double precision,
    ok_streak         integer DEFAULT 0 NOT NULL,
    created_by        text,
    created_at        timestamp with time zone DEFAULT now() NOT NULL,
    updated_at        timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT alert_rule_pkey PRIMARY KEY (id),
    CONSTRAINT alert_rule_scope_id_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT alert_rule_metric_ck CHECK ((metric ~ '^[a-z_]+(\.[a-z_]+)+$'::text)),
    CONSTRAINT alert_rule_comparator_ck CHECK ((comparator = ANY (ARRAY['>'::text, '>='::text, '<'::text, '<='::text]))),
    CONSTRAINT alert_rule_window_ck CHECK ((window_seconds = ANY (ARRAY[300, 900, 3600, 21600, 86400]))),
    CONSTRAINT alert_rule_min_samples_ck CHECK ((min_samples >= 1)),
    CONSTRAINT alert_rule_severity_ck CHECK ((severity = ANY (ARRAY['warning'::text, 'critical'::text]))),
    CONSTRAINT alert_rule_repeat_ck CHECK ((repeat_seconds = ANY (ARRAY[3600, 14400, 86400]))),
    CONSTRAINT alert_rule_outcome_ck CHECK ((last_outcome = ANY (ARRAY['ok'::text, 'breach'::text, 'no_data'::text, 'slow'::text]))),
    CONSTRAINT alert_rule_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX alert_rule_name_uq ON public.alert_rule USING btree (tenant_id, project_id, environment_id, lower(name));
-- The evaluator reads the due rules of every tenant.
CREATE INDEX alert_rule_due_idx ON public.alert_rule USING btree (next_eval_at) WHERE enabled;
CREATE INDEX alert_rule_project_idx ON public.alert_rule USING btree (tenant_id, project_id, environment_id);

CREATE TABLE public.alert_rule_channel (
    tenant_id  text NOT NULL,
    project_id text NOT NULL,
    rule_id    text NOT NULL,
    channel_id text NOT NULL,
    CONSTRAINT alert_rule_channel_pkey PRIMARY KEY (rule_id, channel_id),
    CONSTRAINT alert_rule_channel_rule_fk FOREIGN KEY (tenant_id, project_id, rule_id) REFERENCES public.alert_rule(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_rule_channel_channel_fk FOREIGN KEY (tenant_id, project_id, channel_id) REFERENCES public.alert_channel(tenant_id, project_id, id) ON DELETE CASCADE
);
CREATE INDEX alert_rule_channel_channel_idx ON public.alert_rule_channel USING btree (channel_id);

CREATE TABLE public.alert_episode (
    id             text NOT NULL,
    tenant_id      text NOT NULL,
    project_id     text NOT NULL,
    environment_id text NOT NULL,
    rule_id        text NOT NULL,
    started_at     timestamp with time zone NOT NULL,
    ended_at       timestamp with time zone,
    end_reason     text,
    first_value    double precision NOT NULL,
    last_value     double precision NOT NULL,
    worst_value    double precision NOT NULL,
    -- It started while the rule was silenced.
    silenced       boolean DEFAULT false NOT NULL,
    -- When the notice of the episode was last written; null when none was.
    last_sent_at   timestamp with time zone,
    CONSTRAINT alert_episode_pkey PRIMARY KEY (id),
    CONSTRAINT alert_episode_scope_id_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT alert_episode_end_reason_ck CHECK ((end_reason = ANY (ARRAY['resolved'::text, 'disabled'::text, 'edited'::text]))),
    CONSTRAINT alert_episode_rule_fk FOREIGN KEY (tenant_id, project_id, rule_id) REFERENCES public.alert_rule(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_episode_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE
);
-- One open episode per rule.
CREATE UNIQUE INDEX alert_episode_open_uq ON public.alert_episode USING btree (rule_id) WHERE (ended_at IS NULL);
CREATE INDEX alert_episode_list_idx ON public.alert_episode USING btree (tenant_id, project_id, (((ended_at IS NULL)::integer)), started_at DESC, id);
CREATE INDEX alert_episode_env_idx ON public.alert_episode USING btree (tenant_id, project_id, environment_id, (((ended_at IS NULL)::integer)), started_at DESC, id);
CREATE INDEX alert_episode_rule_idx ON public.alert_episode USING btree (rule_id, (((ended_at IS NULL)::integer)), started_at DESC, id);
CREATE INDEX alert_episode_ended_idx ON public.alert_episode USING btree (ended_at) WHERE (ended_at IS NOT NULL);

CREATE TABLE public.alert_delivery (
    id              text NOT NULL,
    tenant_id       text NOT NULL,
    project_id      text NOT NULL,
    -- Null for a test message.
    episode_id      text,
    channel_id      text NOT NULL,
    event           text NOT NULL,
    payload         jsonb NOT NULL,
    status          text NOT NULL,
    attempts        integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    last_status     integer,
    last_reason     text DEFAULT ''::text NOT NULL,
    created_at      timestamp with time zone DEFAULT now() NOT NULL,
    sent_at         timestamp with time zone,
    CONSTRAINT alert_delivery_pkey PRIMARY KEY (id),
    CONSTRAINT alert_delivery_event_ck CHECK ((event = ANY (ARRAY['firing'::text, 'resolved'::text, 'repeat'::text, 'test'::text]))),
    CONSTRAINT alert_delivery_status_ck CHECK ((status = ANY (ARRAY['pending'::text, 'sent'::text, 'failed'::text]))),
    CONSTRAINT alert_delivery_episode_fk FOREIGN KEY (tenant_id, project_id, episode_id) REFERENCES public.alert_episode(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT alert_delivery_channel_fk FOREIGN KEY (tenant_id, project_id, channel_id) REFERENCES public.alert_channel(tenant_id, project_id, id) ON DELETE CASCADE
);
CREATE INDEX alert_delivery_due_idx ON public.alert_delivery USING btree (next_attempt_at) WHERE (status = 'pending'::text);
CREATE INDEX alert_delivery_channel_idx ON public.alert_delivery USING btree (channel_id, created_at DESC);
CREATE INDEX alert_delivery_episode_idx ON public.alert_delivery USING btree (episode_id);
CREATE INDEX alert_delivery_finished_idx ON public.alert_delivery USING btree (created_at) WHERE (status <> 'pending'::text);

ALTER TABLE ONLY public.alert_channel FORCE ROW LEVEL SECURITY;
ALTER TABLE public.alert_channel ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.alert_rule FORCE ROW LEVEL SECURITY;
ALTER TABLE public.alert_rule ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.alert_rule_channel FORCE ROW LEVEL SECURITY;
ALTER TABLE public.alert_rule_channel ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.alert_episode FORCE ROW LEVEL SECURITY;
ALTER TABLE public.alert_episode ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.alert_delivery FORCE ROW LEVEL SECURITY;
ALTER TABLE public.alert_delivery ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_project_isolation ON public.alert_channel USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
CREATE POLICY tenant_project_isolation ON public.alert_rule USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
CREATE POLICY tenant_project_isolation ON public.alert_rule_channel USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
CREATE POLICY tenant_project_isolation ON public.alert_episode USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
CREATE POLICY tenant_project_isolation ON public.alert_delivery USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

GRANT SELECT, DELETE ON TABLE public.alert_channel, public.alert_rule, public.alert_rule_channel, public.alert_episode, public.alert_delivery TO ctxflow_purger;

GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- The due rules of every tenant, ids only, oldest due first: the evaluator then works each one in its own environment.
-- Rules of a deleted organization, project or environment are not due.
CREATE FUNCTION public.ctxflow_alert_due_rules(p_limit integer) RETURNS TABLE(id text, tenant_id text, environment_id text)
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

-- The rules of the organization of the caller, in every project (the row policy shows one project at a time): the count
-- of the rule limit. It takes the tenant from the transaction, never from an argument.
CREATE FUNCTION public.ctxflow_alert_rule_count() RETURNS bigint
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT count(*) FROM public.alert_rule r WHERE r.tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)
$$;

-- Deletes up to p_limit rows that ended more than p_days days ago: closed episodes (their deliveries go with them) and
-- finished deliveries. Returns how many it deleted itself.
CREATE FUNCTION public.ctxflow_alert_purge(p_limit integer, p_days integer) RETURNS bigint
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

REVOKE ALL ON FUNCTION public.ctxflow_alert_due_rules(integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_alert_due_rules(integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_alert_due_rules(integer) OWNER TO ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_alert_rule_count() FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_alert_rule_count() TO ctxflow_app;
ALTER FUNCTION public.ctxflow_alert_rule_count() OWNER TO ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_alert_purge(integer, integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_alert_purge(integer, integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_alert_purge(integer, integer) OWNER TO ctxflow_purger;

REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP FUNCTION public.ctxflow_alert_purge(integer, integer);
DROP FUNCTION public.ctxflow_alert_rule_count();
DROP FUNCTION public.ctxflow_alert_due_rules(integer);
-- migration-check: allow destructive -- the down of the alerts drops only what the up created
DROP TABLE public.alert_delivery, public.alert_rule_channel, public.alert_episode, public.alert_rule, public.alert_channel;
-- +goose StatementEnd
