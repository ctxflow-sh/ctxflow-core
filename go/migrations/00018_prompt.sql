-- +goose Up
-- +goose StatementBegin
-- Prompt management: the prompts of a project (prompt), their texts (prompt_version), the publications of a prompt in an
-- environment (prompt_rollout) and the versions each publication serves, with their weights (prompt_rollout_variant).
--
-- Versions and publications are never changed: the app role may not update them. The newest publication of a prompt in
-- an environment is the live one.
--
-- ctxflow_purge_step keeps its previous text, with one more table in its list: prompt_rollout (its variants go with it).
-- Prompts and their versions have no environment; they go with the row of their project, by its foreign key.

CREATE TABLE public.prompt (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    archived_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT prompt_pkey PRIMARY KEY (id),
    CONSTRAINT prompt_name_uq UNIQUE (tenant_id, project_id, name),
    CONSTRAINT prompt_scope_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT prompt_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE public.prompt_version (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    prompt_id text NOT NULL,
    version integer NOT NULL,
    text text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT prompt_version_pkey PRIMARY KEY (id),
    CONSTRAINT prompt_version_number_uq UNIQUE (prompt_id, version),
    CONSTRAINT prompt_version_scope_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT prompt_version_number_ck CHECK ((version > 0)),
    CONSTRAINT prompt_version_prompt_fk FOREIGN KEY (tenant_id, project_id, prompt_id) REFERENCES public.prompt(tenant_id, project_id, id) ON DELETE CASCADE
);

-- created_at grows with every publication of a prompt in an environment, so the newest one is never a tie.
CREATE TABLE public.prompt_rollout (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    prompt_id text NOT NULL,
    environment_id text NOT NULL,
    seed text NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT prompt_rollout_pkey PRIMARY KEY (id),
    CONSTRAINT prompt_rollout_scope_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT prompt_rollout_newest_uq UNIQUE (tenant_id, project_id, prompt_id, environment_id, created_at),
    CONSTRAINT prompt_rollout_prompt_fk FOREIGN KEY (tenant_id, project_id, prompt_id) REFERENCES public.prompt(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT prompt_rollout_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE
);

CREATE INDEX prompt_rollout_environment_idx ON public.prompt_rollout USING btree (tenant_id, project_id, environment_id);

CREATE TABLE public.prompt_rollout_variant (
    rollout_id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    version_id text NOT NULL,
    weight integer NOT NULL,
    CONSTRAINT prompt_rollout_variant_pkey PRIMARY KEY (rollout_id, version_id),
    CONSTRAINT prompt_rollout_variant_weight_ck CHECK (((weight >= 1) AND (weight <= 100))),
    CONSTRAINT prompt_rollout_variant_rollout_fk FOREIGN KEY (tenant_id, project_id, rollout_id) REFERENCES public.prompt_rollout(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT prompt_rollout_variant_version_fk FOREIGN KEY (tenant_id, project_id, version_id) REFERENCES public.prompt_version(tenant_id, project_id, id) ON DELETE CASCADE
);

CREATE INDEX prompt_rollout_variant_version_idx ON public.prompt_rollout_variant USING btree (version_id);

-- A publication serves versions of its own prompt only. The variant does not repeat the prompt, so no foreign key can
-- say it.
CREATE FUNCTION public.ctxflow_prompt_variant_check() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO ''
    AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM public.prompt_rollout r
    JOIN public.prompt_version v ON v.tenant_id = r.tenant_id AND v.project_id = r.project_id AND v.prompt_id = r.prompt_id
    WHERE r.tenant_id = NEW.tenant_id AND r.project_id = NEW.project_id AND r.id = NEW.rollout_id AND v.id = NEW.version_id
  ) THEN
    RAISE EXCEPTION 'version % is not of the prompt of rollout %', NEW.version_id, NEW.rollout_id
      USING ERRCODE = 'foreign_key_violation', CONSTRAINT = 'prompt_rollout_variant_prompt_fk';
  END IF;
  RETURN NEW;
END
$$;

CREATE TRIGGER prompt_rollout_variant_prompt BEFORE INSERT OR UPDATE ON public.prompt_rollout_variant
    FOR EACH ROW EXECUTE FUNCTION public.ctxflow_prompt_variant_check();

ALTER TABLE ONLY public.prompt FORCE ROW LEVEL SECURITY;
ALTER TABLE public.prompt ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.prompt USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.prompt TO ctxflow_purger;

ALTER TABLE ONLY public.prompt_version FORCE ROW LEVEL SECURITY;
ALTER TABLE public.prompt_version ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.prompt_version USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.prompt_version TO ctxflow_purger;

ALTER TABLE ONLY public.prompt_rollout FORCE ROW LEVEL SECURITY;
ALTER TABLE public.prompt_rollout ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.prompt_rollout USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.prompt_rollout TO ctxflow_purger;

ALTER TABLE ONLY public.prompt_rollout_variant FORCE ROW LEVEL SECURITY;
ALTER TABLE public.prompt_rollout_variant ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.prompt_rollout_variant USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.prompt_rollout_variant TO ctxflow_purger;

REVOKE UPDATE ON TABLE public.prompt_version, public.prompt_rollout, public.prompt_rollout_variant FROM ctxflow_app;

GRANT CREATE ON SCHEMA public TO ctxflow_purger;
SET LOCAL ROLE ctxflow_purger;

CREATE OR REPLACE FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer) RETURNS TABLE(rows_deleted bigint, finished boolean)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $_$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_since timestamptz;
  v_tables constant text[] := ARRAY[
    'span_text', 'span_document', 'span_artifact_ref', 'span_artifact_pair', 'span_chunk', 'span_link',
    'span_event', 'span', 'span_rebuild_cursor', 'annotation_queue_item', 'annotation_queue', 'score',
    'evaluator_run_item', 'evaluator_run', 'prompt_rollout',
    'evidence_event', 'evidence_chain_head', 'api_key'];
  v_table text;
  v_n bigint;
  v_remaining bigint := v_batch;
  v_total bigint := 0;
  v_counts jsonb := '{}';
  v_done boolean := false;
  v_by text;
  v_at timestamptz;
BEGIN
  -- A deletion that was expedited (ctxflow_expedite_deletion) counts as past its grace period.
  -- Lock order (the same as ctxflow_cancel_deletion, 0080): the row of the target first (the
  -- environment; the project; the organization, then its marker), then, for an environment, its chain
  -- head and cursors. The row is locked BEFORE `deleted_at` is read, so a restore that holds the
  -- lock commits first and this step then sees the target live and raises; and the final DELETEs
  -- of the containers re-check the mark, so nothing restored is ever deleted.
  IF p_scope = 'environment' THEN
    SELECT e.deleted_at INTO v_since
    FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR (v_since > now() - public.ctxflow_purge_grace()
        AND NOT public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_since)) THEN
      RAISE EXCEPTION 'environment % is not past its grace period', p_environment;
    END IF;
    -- The locks of ingestion (head) and of the span rebuild (cursor).
    PERFORM 1 FROM public.evidence_chain_head h
      WHERE h.tenant_id = p_tenant AND h.project_id = p_project AND h.environment_id = p_environment FOR UPDATE;
    PERFORM 1 FROM public.span_rebuild_cursor c
      WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = p_environment FOR UPDATE;
    -- The annotation queues, in id order, before any of their turns (see ctxflow_erasure_step).
    PERFORM 1 FROM public.annotation_queue q
      WHERE q.tenant_id = p_tenant AND q.project_id = p_project AND q.environment_id = p_environment ORDER BY q.id FOR UPDATE;
    FOREACH v_table IN ARRAY v_tables LOOP
      EXECUTE format(
        'WITH d AS (DELETE FROM public.%1$I WHERE ctid IN (SELECT x.ctid FROM public.%1$I x '
        'WHERE x.tenant_id = $1 AND x.project_id = $2 AND x.environment_id = $3 LIMIT $4) RETURNING 1) '
        'SELECT count(*) FROM d', v_table)
        INTO v_n USING p_tenant, p_project, p_environment, v_remaining;
      IF v_n > 0 THEN
        v_counts := v_counts || jsonb_build_object(v_table, v_n);
        v_total := v_total + v_n;
        v_remaining := v_remaining - v_n;
      END IF;
      EXIT WHEN v_remaining <= 0;
    END LOOP;
    IF v_remaining > 0 THEN
      DELETE FROM public.job_execution j
        WHERE j.tenant_id = p_tenant AND j.project_id = p_project AND j.environment_id = p_environment;
      GET DIAGNOSTICS v_n = ROW_COUNT;
      IF v_n > 0 THEN
        v_counts := v_counts || jsonb_build_object('job_execution', v_n);
        v_total := v_total + v_n;
      END IF;
      DELETE FROM public.environment e
        WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
          AND e.deleted_at IS NOT NULL;
      v_counts := v_counts || '{"environment": 1}';
      v_total := v_total + 1;
      v_done := true;
    END IF;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_since
    FROM public.project p
    WHERE p.tenant_id = p_tenant AND p.id = p_project
    FOR NO KEY UPDATE;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since IS NULL OR (v_since > now() - public.ctxflow_purge_grace()
        AND NOT public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_since)) THEN
      RAISE EXCEPTION 'project % is not past its grace period', p_project;
    END IF;
    DELETE FROM public.job_execution j
      WHERE j.tenant_id = p_tenant AND j.project_id = p_project
        AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p_tenant AND e.project_id = p_project);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    DELETE FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"project": 1}';
      v_total := 1;
      IF v_n > 0 THEN
        v_counts := v_counts || jsonb_build_object('job_execution', v_n);
        v_total := v_total + v_n;
      END IF;
    END IF;
  ELSIF p_scope = 'organization' THEN
    PERFORM 1 FROM public.organization g WHERE g.id = p_tenant FOR NO KEY UPDATE;
    SELECT o.requested_at INTO v_since FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN
      RETURN QUERY SELECT 0::bigint, true;
      RETURN;
    END IF;
    IF v_since > now() - public.ctxflow_purge_grace()
       AND NOT public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_since) THEN
      RAISE EXCEPTION 'organization % is not past its grace period', p_tenant;
    END IF;
    DELETE FROM public.job_execution j
      WHERE j.tenant_id = p_tenant
        AND NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = p_tenant);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    DELETE FROM public.organization g
      WHERE g.id = p_tenant
        AND EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = g.id)
        AND NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = g.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"organization": 1}';
      v_total := 1;
      IF v_n > 0 THEN
        v_counts := v_counts || jsonb_build_object('job_execution', v_n);
        v_total := v_total + v_n;
      END IF;
    END IF;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;

  IF v_total > 0 THEN
    -- Who asked, and when: the earliest request that covers the target.
    SELECT a.requested_by, a.requested_at INTO v_by, v_at
    FROM public.purge_audit a
    WHERE a.event = 'requested' AND a.tenant_id = p_tenant
      AND (
        (p_scope = 'environment' AND ((a.scope = 'environment' AND a.environment_id = p_environment)
          OR (a.scope = 'project' AND a.project_id = p_project) OR a.scope = 'organization'))
        OR (p_scope = 'project' AND ((a.scope = 'project' AND a.project_id = p_project) OR a.scope = 'organization'))
        OR (p_scope = 'organization' AND a.scope = 'organization'))
    ORDER BY a.requested_at
    LIMIT 1;
    INSERT INTO public.purge_audit
      (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at, purged_at, row_counts, complete)
    VALUES
      (gen_random_uuid()::text, 'purged', p_scope, p_tenant, p_project, p_environment, v_by, v_at, now(), v_counts, v_done);
  END IF;
  RETURN QUERY SELECT v_total, v_done;
END
$_$;

RESET ROLE;

REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd
