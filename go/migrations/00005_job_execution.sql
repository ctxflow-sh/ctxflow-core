-- +goose Up
-- +goose StatementBegin
-- Background jobs (platform/runs): the queue table of gue v6 and the table of executions.
--
-- gue_jobs is the queue of the executor: one row per pending step, deleted when the step ends. Its arguments hold the
-- id of an execution and nothing else. The table is gue's own schema (migrations/schema.sql of v6.0.1); this migration
-- owns it, the library never creates it.
CREATE TABLE public.gue_jobs (
    job_id text NOT NULL,
    priority smallint NOT NULL,
    run_at timestamp with time zone NOT NULL,
    job_type text NOT NULL,
    args bytea NOT NULL,
    error_count integer DEFAULT 0 NOT NULL,
    last_error text,
    queue text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL
);

ALTER TABLE ONLY public.gue_jobs
    ADD CONSTRAINT gue_jobs_pkey PRIMARY KEY (job_id);

CREATE INDEX idx_gue_jobs_selector ON public.gue_jobs USING btree (queue, run_at, priority);

-- One row per execution of a background job. A null tenant is an instance-scoped execution (the sweeps); with a tenant
-- it belongs to that organization, and with a project and an environment to that environment. The state, the cursor and
-- the result live here only; the queue row carries the id.
CREATE TABLE public.job_execution (
    id text NOT NULL,
    kind text NOT NULL,
    tenant_id text,
    project_id text,
    environment_id text,
    status text DEFAULT 'queued'::text NOT NULL,
    input jsonb DEFAULT '{}'::jsonb NOT NULL,
    cursor jsonb,
    result jsonb,
    phase text,
    phase_index integer DEFAULT 0 NOT NULL,
    phase_count integer DEFAULT 0 NOT NULL,
    done bigint DEFAULT 0 NOT NULL,
    total bigint,
    note jsonb,
    attempts integer DEFAULT 0 NOT NULL,
    error text,
    requested_by text,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    heartbeat_at timestamp with time zone,
    finished_at timestamp with time zone,
    CONSTRAINT job_execution_pkey PRIMARY KEY (id),
    CONSTRAINT job_execution_status_ck CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'succeeded'::text, 'failed'::text]))),
    CONSTRAINT job_execution_scope_ck CHECK (((project_id IS NULL OR tenant_id IS NOT NULL) AND (environment_id IS NULL OR project_id IS NOT NULL)))
);

ALTER TABLE ONLY public.job_execution FORCE ROW LEVEL SECURITY;
ALTER TABLE public.job_execution ENABLE ROW LEVEL SECURITY;

-- The list of one environment and the latest execution of a kind.
CREATE INDEX job_execution_scope_kind_idx ON public.job_execution USING btree (tenant_id, project_id, environment_id, kind, requested_at DESC);

-- One active execution per kind and scope.
CREATE UNIQUE INDEX job_execution_active_idx ON public.job_execution USING btree (kind, COALESCE(tenant_id, ''::text), COALESCE(project_id, ''::text), COALESCE(environment_id, ''::text)) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

-- The history clean-up reads the finished executions oldest first.
CREATE INDEX job_execution_finished_idx ON public.job_execution USING btree (finished_at) WHERE (finished_at IS NOT NULL);

-- Start-up and the monitoring of what is not finished.
CREATE INDEX job_execution_open_idx ON public.job_execution USING btree (status, heartbeat_at) WHERE (status = ANY (ARRAY['queued'::text, 'running'::text]));

-- A tenant sees and writes its own executions only. Instance executions have no tenant: they are read and written with
-- no tenant set, and no tenant sees them. The default privileges give the app role every DML right on the table; it
-- never deletes here (the history clean-up and the purge do, through functions of the purger role).
CREATE POLICY tenant_isolation ON public.job_execution
    USING ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)))
    WITH CHECK ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

-- The purger role (BYPASSRLS) owns the functions that cross tenants: the purge step deletes the executions of what it
-- purges, the scope lookup finds the tenant of an execution from its id, and the trim removes old history.
GRANT SELECT, DELETE ON TABLE public.job_execution TO ctxflow_purger;
REVOKE DELETE ON TABLE public.job_execution FROM ctxflow_app;

GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- The scope of an execution, from its id alone: the runner finds the tenant of a queued step with it, then enters that tenant.
CREATE FUNCTION public.ctxflow_job_execution_scope(p_id text) RETURNS TABLE(tenant_id text, project_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT j.tenant_id, j.project_id, j.environment_id FROM public.job_execution j WHERE j.id = p_id
$$;

-- Deletes up to p_limit finished executions that ended more than p_days days ago, oldest first. It never deletes an
-- active one, nor the latest finished one (succeeded or failed, by request time) of its kind and scope. Candidates come
-- from job_execution_finished_idx; the check of the latest one reads the scope index with equality (or IS NULL for the
-- instance), never IS NOT DISTINCT FROM, which cannot use it. Only the two scopes that exist today are handled (the
-- instance, and an environment with its tenant, project and environment): a row with a tenant but no environment is
-- never trimmed, and the scope check of the library does not allow one. Returns how many it deleted.
CREATE FUNCTION public.ctxflow_job_execution_trim(p_days integer, p_limit integer) RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_n bigint;
BEGIN
  WITH d AS (
    DELETE FROM public.job_execution x
    WHERE x.id IN (
      SELECT e.id FROM public.job_execution e
      WHERE e.finished_at IS NOT NULL
        AND e.finished_at < now() - make_interval(days => p_days)
        AND e.status IN ('succeeded', 'failed')
        AND CASE WHEN e.tenant_id IS NULL THEN EXISTS (
              SELECT 1 FROM public.job_execution n
              WHERE n.tenant_id IS NULL AND n.project_id IS NULL AND n.environment_id IS NULL
                AND n.kind = e.kind AND n.requested_at >= e.requested_at
                AND n.status IN ('succeeded', 'failed') AND (n.requested_at, n.id) > (e.requested_at, e.id))
            ELSE EXISTS (
              SELECT 1 FROM public.job_execution n
              WHERE n.tenant_id = e.tenant_id AND n.project_id = e.project_id AND n.environment_id = e.environment_id
                AND n.kind = e.kind AND n.requested_at >= e.requested_at
                AND n.status IN ('succeeded', 'failed') AND (n.requested_at, n.id) > (e.requested_at, e.id))
            END
      ORDER BY e.finished_at
      LIMIT greatest(p_limit, 1))
    RETURNING 1)
  SELECT count(*) INTO v_n FROM d;
  RETURN v_n;
END
$$;

REVOKE ALL ON FUNCTION public.ctxflow_job_execution_scope(text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_job_execution_scope(text) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_job_execution_scope(text) OWNER TO ctxflow_purger;

REVOKE ALL ON FUNCTION public.ctxflow_job_execution_trim(integer, integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_job_execution_trim(integer, integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_job_execution_trim(integer, integer) OWNER TO ctxflow_purger;

-- The purge step of the baseline, with one more table: the executions of an environment, a project or an organization go
-- with their owner. The rest of the function is the baseline text.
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
    'span_event', 'span', 'span_rebuild_cursor',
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
