-- +goose Up
-- +goose StatementBegin
-- The model as a judge: the evaluators of a project (evaluator), the texts of their prompts (evaluator_version), the runs
-- of an evaluator over the turns of an environment (evaluator_run) and the turns of each run (evaluator_run_item).
--
-- The deletion functions keep their previous text, with these changes only:
--
--   ctxflow_erasure_step    deletes the turns of the traces of the request from the runs
--   ctxflow_erasure_finish  does not close the request while one of them is left, and deletes the scores of the
--                           conversations with no span in its environments, unless a trace of the environment is still
--                           pending erasure (that request, or its cancellation, does it)
--   ctxflow_purge_step      has two more tables in its list: evaluator_run_item and evaluator_run. Evaluators and their
--                           versions have no environment; they go with the row of their project, by its foreign key.

-- An evaluator fills one score field. current_version_id is the prompt the project wrote; null means the prompt built in
-- the server, which only the built-in evaluators have. config_id is null while the field of a built-in evaluator has not
-- been created yet.
CREATE TABLE public.evaluator (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL,
    config_id text,
    current_version_id text,
    archived_at timestamp with time zone,
    CONSTRAINT evaluator_pkey PRIMARY KEY (id),
    CONSTRAINT evaluator_name_uq UNIQUE (tenant_id, project_id, name),
    CONSTRAINT evaluator_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT evaluator_config_fk FOREIGN KEY (tenant_id, project_id, config_id) REFERENCES public.score_config(tenant_id, project_id, id) ON DELETE CASCADE
);

-- One text of a prompt, never changed. created_by is null for a text built in the server.
CREATE TABLE public.evaluator_version (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    evaluator_id text NOT NULL,
    version integer NOT NULL,
    instructions text NOT NULL,
    created_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT evaluator_version_pkey PRIMARY KEY (id),
    CONSTRAINT evaluator_version_number_uq UNIQUE (evaluator_id, version),
    CONSTRAINT evaluator_version_evaluator_fk FOREIGN KEY (evaluator_id) REFERENCES public.evaluator(id) ON DELETE CASCADE,
    CONSTRAINT evaluator_version_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE public.evaluator ADD CONSTRAINT evaluator_current_version_fk
    FOREIGN KEY (current_version_id) REFERENCES public.evaluator_version(id) ON DELETE SET NULL;

-- llm_connection_id is null once the connection was deleted.
CREATE TABLE public.evaluator_run (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    evaluator_version_id text NOT NULL,
    llm_connection_id text,
    model text NOT NULL,
    filter jsonb NOT NULL,
    requested_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    cancel_requested_at timestamp with time zone,
    finished_at timestamp with time zone,
    CONSTRAINT evaluator_run_pkey PRIMARY KEY (id),
    CONSTRAINT evaluator_run_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT evaluator_run_version_fk FOREIGN KEY (evaluator_version_id) REFERENCES public.evaluator_version(id) ON DELETE CASCADE,
    CONSTRAINT evaluator_run_connection_fk FOREIGN KEY (llm_connection_id) REFERENCES public.llm_connection(id) ON DELETE SET NULL
);

CREATE INDEX evaluator_run_created_idx ON public.evaluator_run USING btree (tenant_id, project_id, environment_id, created_at, id);

CREATE TABLE public.evaluator_run_item (
    run_id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    trace_id text NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    reason text,
    attempts integer DEFAULT 0 NOT NULL,
    input_tokens bigint DEFAULT 0 NOT NULL,
    output_tokens bigint DEFAULT 0 NOT NULL,
    CONSTRAINT evaluator_run_item_pkey PRIMARY KEY (run_id, trace_id),
    CONSTRAINT evaluator_run_item_status_ck CHECK ((status = ANY (ARRAY['pending'::text, 'claimed'::text, 'scored'::text, 'skipped'::text, 'failed'::text]))),
    CONSTRAINT evaluator_run_item_run_fk FOREIGN KEY (run_id) REFERENCES public.evaluator_run(id) ON DELETE CASCADE,
    CONSTRAINT evaluator_run_item_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE
);

CREATE INDEX evaluator_run_item_trace_idx ON public.evaluator_run_item USING btree (tenant_id, project_id, environment_id, trace_id);

ALTER TABLE public.score ADD CONSTRAINT score_evaluator_run_fk
    FOREIGN KEY (evaluator_run_id) REFERENCES public.evaluator_run(id) ON DELETE SET NULL;

CREATE INDEX score_evaluator_run_idx ON public.score USING btree (evaluator_run_id) WHERE (evaluator_run_id IS NOT NULL);

ALTER TABLE ONLY public.evaluator FORCE ROW LEVEL SECURITY;
ALTER TABLE public.evaluator ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.evaluator USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.evaluator TO ctxflow_purger;

ALTER TABLE ONLY public.evaluator_version FORCE ROW LEVEL SECURITY;
ALTER TABLE public.evaluator_version ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.evaluator_version USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.evaluator_version TO ctxflow_purger;

ALTER TABLE ONLY public.evaluator_run FORCE ROW LEVEL SECURITY;
ALTER TABLE public.evaluator_run ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.evaluator_run USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.evaluator_run TO ctxflow_purger;

ALTER TABLE ONLY public.evaluator_run_item FORCE ROW LEVEL SECURITY;
ALTER TABLE public.evaluator_run_item ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.evaluator_run_item USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, DELETE ON TABLE public.evaluator_run_item TO ctxflow_purger;

-- The built-in evaluators of the projects that already exist, written as the purger role (see the score fields). The
-- server has its own copy for new projects.
GRANT INSERT ON TABLE public.evaluator TO ctxflow_purger;

SET LOCAL ROLE ctxflow_purger;

INSERT INTO public.evaluator (id, tenant_id, project_id, name, config_id)
SELECT gen_random_uuid()::text, p.tenant_id, p.id, d.name, c.id
FROM public.project p
CROSS JOIN (VALUES ('groundedness'), ('answers_question')) AS d(name)
LEFT JOIN public.score_config c
  ON c.tenant_id = p.tenant_id AND c.project_id = p.id AND c.name = d.name AND d.name = 'groundedness' AND c.value_type = 'number';

RESET ROLE;

REVOKE INSERT ON TABLE public.evaluator FROM ctxflow_purger;

GRANT CREATE ON SCHEMA public TO ctxflow_purger;
SET LOCAL ROLE ctxflow_purger;

CREATE OR REPLACE FUNCTION public.ctxflow_erasure_finish(p_id text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_x public.end_user_erasure%ROWTYPE;
  v_traces bigint;
  v_conversation_scores bigint;
  v_environments text[];
  v_counts jsonb;
BEGIN
  SELECT * INTO v_x FROM public.end_user_erasure x WHERE x.id = p_id FOR UPDATE;
  IF NOT FOUND OR v_x.status <> 'pending' OR v_x.requested_at > clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'erasure % is not pending and past its grace period', p_id;
  END IF;
  IF EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.evidence_event e
         ON e.tenant_id = t.tenant_id AND e.project_id = t.project_id
        AND e.environment_id = t.environment_id AND e.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.span_text s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.span s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.score s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.annotation_queue_item i
         ON i.tenant_id = t.tenant_id AND i.project_id = t.project_id
        AND i.environment_id = t.environment_id AND i.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.end_user_erasure_trace t
       JOIN public.evaluator_run_item s
         ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
        AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
       WHERE t.erasure_id = p_id)
     OR EXISTS (
       SELECT 1 FROM public.score s
       WHERE s.tenant_id = v_x.tenant_id AND s.project_id = v_x.project_id
         AND s.source IN ('end_user', 'api') AND s.author_key = v_x.user_ref) THEN
    RETURN false;
  END IF;
  SELECT count(*) INTO v_traces FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  v_counts := jsonb_build_object(
    'traces', v_traces,
    'spans', coalesce((v_x.counts ->> 'tombstoned')::bigint, 0),
    'text', coalesce((v_x.counts ->> 'text')::bigint, 0),
    'scores', coalesce((v_x.counts ->> 'scores')::bigint, 0));
  -- The lookup rows of the user and of every user named in the erased traces go too.
  DELETE FROM public.end_user_trace u
    WHERE u.tenant_id = v_x.tenant_id AND u.project_id = v_x.project_id AND u.user_ref = v_x.user_ref;
  DELETE FROM public.end_user_trace u
    USING public.end_user_erasure_trace t
    WHERE t.erasure_id = p_id AND u.tenant_id = t.tenant_id AND u.project_id = t.project_id
      AND u.environment_id = t.environment_id AND u.trace_id = t.trace_id;
  SELECT coalesce(array_agg(DISTINCT t.environment_id), '{}') INTO v_environments
    FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  DELETE FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  -- A conversation whose spans are all gone went with this request, or with one that ran while this one hid turns of
  -- the environment. While another trace of the environment is pending it cannot be told apart from a hidden one.
  WITH scored AS (
    SELECT DISTINCT c.environment_id, c.conversation_ref FROM public.score c
    WHERE c.tenant_id = v_x.tenant_id AND c.project_id = v_x.project_id AND c.environment_id = ANY (v_environments)
      AND c.conversation_ref IS NOT NULL
  ), ended AS MATERIALIZED (
    SELECT d.environment_id, d.conversation_ref FROM scored d
    WHERE NOT EXISTS (SELECT 1 FROM public.span p
                      WHERE p.tenant_id = v_x.tenant_id AND p.project_id = v_x.project_id
                        AND p.environment_id = d.environment_id AND p.conversation_ref = d.conversation_ref)
      AND NOT EXISTS (SELECT 1 FROM public.end_user_erasure_trace h
                      WHERE h.tenant_id = v_x.tenant_id AND h.project_id = v_x.project_id
                        AND h.environment_id = d.environment_id)
  ), gone AS (
    DELETE FROM public.score s USING ended
    WHERE s.tenant_id = v_x.tenant_id AND s.project_id = v_x.project_id
      AND s.environment_id = ended.environment_id AND s.conversation_ref = ended.conversation_ref
    RETURNING 1)
  SELECT count(*) INTO v_conversation_scores FROM gone;
  v_counts := jsonb_set(v_counts, '{scores}', to_jsonb((v_counts ->> 'scores')::bigint + v_conversation_scores));
  UPDATE public.end_user_erasure x
    SET status = 'done', user_ref = NULL, done_at = now(), counts = v_counts
    WHERE x.id = p_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at, purged_at, row_counts, complete)
  VALUES
    (gen_random_uuid()::text, 'purged', 'end_user', v_x.tenant_id, v_x.project_id,
     v_x.requested_by, v_x.requested_at, now(), v_counts, true);
  RETURN true;
END
$$;

CREATE OR REPLACE FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer) RETURNS TABLE(rows_done bigint, complete boolean, environment_ids text[])
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_x public.end_user_erasure%ROWTYPE;
  v_spans bigint;
  v_text bigint := 0;
  v_proj bigint := 0;
  v_scores bigint := 0;
  v_authored bigint := 0;
  v_queued bigint := 0;
  v_items bigint := 0;
  v_left bigint;
BEGIN
  SELECT * INTO v_x FROM public.end_user_erasure x WHERE x.id = p_id FOR UPDATE;
  IF NOT FOUND OR v_x.status <> 'pending' OR v_x.requested_at > clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'erasure % is not pending and past its grace period', p_id;
  END IF;
  IF NOT (v_x.counts ? 'scanned') THEN
    INSERT INTO public.end_user_erasure_trace (erasure_id, tenant_id, project_id, environment_id, trace_id)
      SELECT p_id, u.tenant_id, u.project_id, u.environment_id, u.trace_id
      FROM public.end_user_trace u
      JOIN public.environment e
        ON e.tenant_id = u.tenant_id AND e.project_id = u.project_id AND e.id = u.environment_id
      WHERE u.tenant_id = v_x.tenant_id AND u.project_id = v_x.project_id
        AND u.user_ref = v_x.user_ref AND e.deleted_at IS NULL
        AND public.ctxflow_trace_names_user(u.tenant_id, u.project_id, u.environment_id, u.trace_id, u.user_ref)
      ON CONFLICT DO NOTHING;
    UPDATE public.end_user_erasure x SET counts = x.counts || '{"scanned": true}' WHERE x.id = p_id;
  END IF;
  WITH picked AS (
    SELECT e.id FROM public.end_user_erasure_trace t
    JOIN public.evidence_event e
      ON e.tenant_id = t.tenant_id AND e.project_id = t.project_id
     AND e.environment_id = t.environment_id AND e.trace_id = t.trace_id
    WHERE t.erasure_id = p_id AND e.redacted_at IS NULL
    LIMIT v_batch
  ), done AS (
    UPDATE public.evidence_event e
      SET payload = '{"redacted": true}'::jsonb, redacted_at = now(),
          trace_id = NULL, span_id = NULL, event_time = NULL
      WHERE e.id IN (SELECT id FROM picked)
      RETURNING 1)
  SELECT count(*) INTO v_spans FROM done;
  v_left := v_batch - v_spans;
  IF v_left > 0 THEN
    WITH picked AS (
      SELECT s.id FROM public.end_user_erasure_trace t
      JOIN public.span_text s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.span_text s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_text FROM done;
    v_left := v_left - v_text;
  END IF;
  IF v_left > 0 THEN
    WITH picked AS (
      SELECT s.id FROM public.end_user_erasure_trace t
      JOIN public.span s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.span s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_proj FROM done;
    v_left := v_left - v_proj;
  END IF;
  IF v_left > 0 THEN
    -- The turns of the traces that wait in an annotation queue, by environment and trace. The queues are locked first,
    -- in id order, then the turns, then the scores below: the lock order of a save on a turn (go/ARCHITECTURE.md).
    PERFORM 1 FROM public.annotation_queue q
      WHERE q.tenant_id = v_x.tenant_id AND q.project_id = v_x.project_id ORDER BY q.id FOR KEY SHARE;
    WITH picked AS (
      SELECT i.id FROM public.end_user_erasure_trace t
      JOIN public.annotation_queue_item i
        ON i.tenant_id = t.tenant_id AND i.project_id = t.project_id
       AND i.environment_id = t.environment_id AND i.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.annotation_queue_item i WHERE i.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_queued FROM done;
    v_left := v_left - v_queued;
  END IF;
  IF v_left > 0 THEN
    -- Every version of every score of the traces, the replaced ones too.
    WITH picked AS (
      SELECT s.id FROM public.end_user_erasure_trace t
      JOIN public.score s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.score s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_scores FROM done;
    v_left := v_left - v_scores;
  END IF;
  IF v_left > 0 THEN
    -- The scores the user gave, on any trace: one that never arrived has no span that names the user.
    WITH picked AS (
      SELECT s.id FROM public.score s
      WHERE s.tenant_id = v_x.tenant_id AND s.project_id = v_x.project_id
        AND s.source IN ('end_user', 'api') AND s.author_key = v_x.user_ref
      LIMIT v_left
    ), done AS (
      DELETE FROM public.score s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_authored FROM done;
    v_left := v_left - v_authored;
  END IF;
  IF v_left > 0 THEN
    -- The turns of the traces in the judge runs.
    WITH picked AS (
      SELECT s.run_id, s.trace_id FROM public.end_user_erasure_trace t
      JOIN public.evaluator_run_item s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.evaluator_run_item s WHERE (s.run_id, s.trace_id) IN (SELECT run_id, trace_id FROM picked) RETURNING 1)
    SELECT count(*) INTO v_items FROM done;
    v_left := v_left - v_items;
  END IF;
  UPDATE public.end_user_erasure x
    SET counts = x.counts
      || jsonb_build_object('tombstoned', coalesce((x.counts ->> 'tombstoned')::bigint, 0) + v_spans)
      || jsonb_build_object('text', coalesce((x.counts ->> 'text')::bigint, 0) + v_text)
      || jsonb_build_object('scores', coalesce((x.counts ->> 'scores')::bigint, 0) + v_scores + v_authored)
    WHERE x.id = p_id;
  rows_done := v_spans + v_text + v_proj + v_scores + v_authored + v_queued + v_items;
  complete := v_left > 0;
  environment_ids := CASE WHEN complete THEN
    (SELECT coalesce(array_agg(DISTINCT t.environment_id), ARRAY[]::text[])
     FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id)
    ELSE ARRAY[]::text[] END;
  RETURN NEXT;
END
$$;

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
    'evaluator_run_item', 'evaluator_run',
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
