-- +goose Up
-- +goose StatementBegin
-- Scores in the deletion functions. Each function keeps its previous text, with these changes only:
--
--   ctxflow_erasure_request accepts a user that no span names when they are the author of a score of source
--                           end_user or api, and keeps in counts the refs of the scored conversations of the traces it
--                           hides: their spans are gone after it, and ctxflow_erasure_finish needs them
--   ctxflow_erasure_step    deletes the scores of the traces of the request, and the ones the user gave (source end_user or api) on any trace
--   ctxflow_erasure_finish  does not close the request while one of them is left, and records how many went
--   ctxflow_purge_step      has one more table in its list: score. The score fields of a project (score_config) have no
--                           environment; they go with the row of their project, by its foreign key.
--
-- Replacing a function keeps its owner and its grants. The owner is the purger role, so it is replaced as that role.

GRANT CREATE ON SCHEMA public TO ctxflow_purger;
SET LOCAL ROLE ctxflow_purger;

CREATE OR REPLACE FUNCTION public.ctxflow_erasure_finish(p_id text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_x public.end_user_erasure%ROWTYPE;
  v_traces bigint;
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
  DELETE FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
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

CREATE OR REPLACE FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text) RETURNS TABLE(erasure_id text, environment_id text, traces bigint, spans bigint)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_id text := gen_random_uuid()::text;
  v_now timestamptz := now();
  v_env record;
  v_total bigint := 0;
  v_spans bigint := 0;
  v_n bigint;
  v_conversations jsonb := '[]';
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: not the tenant or project of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_user IS NULL OR p_user = '' THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: empty user' USING ERRCODE = 'invalid_parameter_value';
  END IF;
  IF p_by IS NULL OR NOT EXISTS (SELECT 1 FROM public.member m
                                 WHERE m.organization_id = p_tenant AND m.user_id = p_by) THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: not a member of the organization'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  PERFORM 1 FROM public.project p
    WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NULL FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'project not found' USING ERRCODE = 'no_data_found';
  END IF;
  IF EXISTS (SELECT 1 FROM public.end_user_erasure x
             WHERE x.tenant_id = p_tenant AND x.project_id = p_project
               AND x.user_ref = p_user AND x.status = 'pending') THEN
    RAISE EXCEPTION 'an erasure for this user is already pending' USING ERRCODE = 'unique_violation';
  END IF;
  INSERT INTO public.end_user_erasure (id, tenant_id, project_id, user_ref, requested_by, requested_at)
    VALUES (v_id, p_tenant, p_project, p_user, p_by, v_now);
  FOR v_env IN
    SELECT e.id FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at IS NULL
    ORDER BY e.id
  LOOP
    INSERT INTO public.end_user_erasure_trace AS x (erasure_id, tenant_id, project_id, environment_id, trace_id)
      SELECT v_id, p_tenant, p_project, v_env.id, m.trace_id
      FROM public.ctxflow_end_user_traces(p_tenant, p_project, v_env.id, p_user) AS m(trace_id)
      ON CONFLICT DO NOTHING;
    GET DIAGNOSTICS v_n = ROW_COUNT;
    IF v_n = 0 THEN CONTINUE; END IF;
    v_conversations := v_conversations || coalesce((
      SELECT jsonb_agg(DISTINCT jsonb_build_object('environment_id', v_env.id, 'ref', s.conversation_ref))
      FROM public.end_user_erasure_trace t
      JOIN public.span s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = v_id AND t.environment_id = v_env.id AND s.conversation_ref IS NOT NULL
        AND EXISTS (SELECT 1 FROM public.score c
                    WHERE c.tenant_id = p_tenant AND c.project_id = p_project AND c.environment_id = v_env.id
                      AND c.conversation_ref = s.conversation_ref)), '[]');
    DELETE FROM public.span s
      WHERE s.tenant_id = p_tenant AND s.project_id = p_project AND s.environment_id = v_env.id
        AND s.trace_id IN (SELECT t.trace_id FROM public.end_user_erasure_trace t
                           WHERE t.erasure_id = v_id AND t.environment_id = v_env.id);
    SELECT count(*) INTO spans FROM public.evidence_event v
      WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = v_env.id
        AND v.kind = 'span' AND v.trace_id IN (SELECT t.trace_id FROM public.end_user_erasure_trace t
                                              WHERE t.erasure_id = v_id AND t.environment_id = v_env.id);
    v_total := v_total + v_n;
    v_spans := v_spans + spans;
    erasure_id := v_id;
    environment_id := v_env.id;
    traces := v_n;
    RETURN NEXT;
  END LOOP;
  IF v_total = 0 AND NOT EXISTS (
       SELECT 1 FROM public.score s
       JOIN public.environment e
         ON e.tenant_id = s.tenant_id AND e.project_id = s.project_id AND e.id = s.environment_id AND e.deleted_at IS NULL
       WHERE s.tenant_id = p_tenant AND s.project_id = p_project
         AND s.source IN ('end_user', 'api') AND s.author_key = p_user) THEN
    RAISE EXCEPTION 'nothing found for this user' USING ERRCODE = 'no_data_found';
  END IF;
  UPDATE public.end_user_erasure x
    SET counts = jsonb_build_object('traces', v_total, 'spans', v_spans, 'conversations', v_conversations)
    WHERE x.id = v_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at, row_counts)
  VALUES
    (gen_random_uuid()::text, 'requested', 'end_user', p_tenant, p_project, p_by, v_now,
     jsonb_build_object('traces', v_total, 'spans', v_spans));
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
  UPDATE public.end_user_erasure x
    SET counts = x.counts
      || jsonb_build_object('tombstoned', coalesce((x.counts ->> 'tombstoned')::bigint, 0) + v_spans)
      || jsonb_build_object('text', coalesce((x.counts ->> 'text')::bigint, 0) + v_text)
      || jsonb_build_object('scores', coalesce((x.counts ->> 'scores')::bigint, 0) + v_scores + v_authored)
    WHERE x.id = p_id;
  rows_done := v_spans + v_text + v_proj + v_scores + v_authored;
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
    'span_event', 'span', 'span_rebuild_cursor', 'score',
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
