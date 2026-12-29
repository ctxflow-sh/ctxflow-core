-- +goose Up
-- +goose StatementBegin
-- The attributes that name an end user are no longer written in SQL. The functions that check, against the sealed
-- ledger, that a trace names a user take the keys as a parameter (text[]); Go derives them from the compatibility
-- table (semconv.EndUserKeys). Only functions change: no table, column, index or data.

-- Needed to hand each SECURITY DEFINER function to its owner role; revoked at the end.
GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- Whether a ledger span of the trace carries the user under one of the keys.
CREATE FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text, p_keys text[]) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.evidence_event e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_env
      AND e.trace_id = p_trace AND e.kind = 'span' AND e.redacted_at IS NULL
      AND EXISTS (
        SELECT 1 FROM unnest(p_keys) AS k(key)
        WHERE e.payload -> 'span' -> 'attributes' @>
          jsonb_build_array(jsonb_build_object('key', k.key, 'value', jsonb_build_object('stringValue', p_user))))
  )
$$;

CREATE FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text, p_keys text[]) RETURNS SETOF text
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT t.trace_id
  FROM public.end_user_trace t
  WHERE t.tenant_id = p_tenant AND t.project_id = p_project AND t.user_ref = p_user
    AND t.environment_id = p_env
    AND public.ctxflow_trace_names_user(p_tenant, p_project, p_env, t.trace_id, p_user, p_keys)
$$;

-- The trigger has no parameters: the ingest transaction sets app.end_user_keys (a JSON array of text) before it
-- inserts into end_user_trace. A pending erasure to follow with no keys set is an error, never a silent skip.
-- The function keeps its signature, owner and grants: it is replaced as its owner (the 00005 pattern).
SET LOCAL ROLE ctxflow_purger;
CREATE OR REPLACE FUNCTION public.ctxflow_end_user_trace_follow() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $fn$
DECLARE
  v_keys text[];
BEGIN
  SELECT coalesce(array_agg(k), ARRAY[]::text[]) INTO v_keys
    FROM jsonb_array_elements_text(coalesce(nullif(current_setting('app.end_user_keys', true), ''), '[]')::jsonb) AS k;
  IF cardinality(v_keys) = 0 AND EXISTS (
       SELECT 1 FROM new_rows n
       JOIN public.end_user_erasure x
         ON x.tenant_id = n.tenant_id AND x.project_id = n.project_id
        AND x.user_ref = n.user_ref AND x.status = 'pending') THEN
    RAISE EXCEPTION 'ctxflow_end_user_trace_follow: app.end_user_keys is not set';
  END IF;
  -- Join first (an index probe per new row), verify only the matches: the ledger check is not
  -- inlinable, and the planner must not run it for rows of users with no pending erasure.
  WITH m AS MATERIALIZED (
    SELECT x.id AS erasure_id, n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.user_ref
    FROM new_rows n
    JOIN public.end_user_erasure x
      ON x.tenant_id = n.tenant_id AND x.project_id = n.project_id
     AND x.user_ref = n.user_ref AND x.status = 'pending')
  INSERT INTO public.end_user_erasure_trace (erasure_id, tenant_id, project_id, environment_id, trace_id)
    SELECT m.erasure_id, m.tenant_id, m.project_id, m.environment_id, m.trace_id
    FROM m
    WHERE public.ctxflow_trace_names_user(m.tenant_id, m.project_id, m.environment_id, m.trace_id, m.user_ref, v_keys)
    ON CONFLICT DO NOTHING;
  RETURN NULL;
END
$fn$;
RESET ROLE;

CREATE FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text, p_keys text[]) RETURNS TABLE(erasure_id text, environment_id text, traces bigint, spans bigint)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $fn$
DECLARE
  v_id text := gen_random_uuid()::text;
  v_now timestamptz := now();
  v_env record;
  v_total bigint := 0;
  v_spans bigint := 0;
  v_n bigint;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_erasure_request: not the tenant or project of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_keys IS NULL OR cardinality(p_keys) = 0 THEN
    RAISE EXCEPTION '%: no end-user keys', 'ctxflow_erasure_request' USING ERRCODE = 'invalid_parameter_value';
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
      FROM public.ctxflow_end_user_traces(p_tenant, p_project, v_env.id, p_user, p_keys) AS m(trace_id)
      ON CONFLICT DO NOTHING;
    GET DIAGNOSTICS v_n = ROW_COUNT;
    IF v_n = 0 THEN CONTINUE; END IF;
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
    SET counts = jsonb_build_object('traces', v_total, 'spans', v_spans)
    WHERE x.id = v_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at, row_counts)
  VALUES
    (gen_random_uuid()::text, 'requested', 'end_user', p_tenant, p_project, p_by, v_now,
     jsonb_build_object('traces', v_total, 'spans', v_spans));
END
$fn$;

ALTER FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text, p_keys text[]) OWNER TO ctxflow_purger;

CREATE FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer, p_keys text[]) RETURNS TABLE(rows_done bigint, complete boolean, environment_ids text[])
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $fn$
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
  v_done bigint;
  v_tbl text;
  v_left bigint;
BEGIN
  IF p_keys IS NULL OR cardinality(p_keys) = 0 THEN
    RAISE EXCEPTION '%: no end-user keys', 'ctxflow_erasure_step' USING ERRCODE = 'invalid_parameter_value';
  END IF;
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
        AND public.ctxflow_trace_names_user(u.tenant_id, u.project_id, u.environment_id, u.trace_id, u.user_ref, p_keys)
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
  -- Delete the text rows first, then the projection rows, within what is left of the batch.
  FOREACH v_tbl IN ARRAY ARRAY['span_text', 'span'] LOOP
    EXIT WHEN v_left <= 0;
    EXECUTE format($q$
      WITH picked AS (
        SELECT s.id FROM public.end_user_erasure_trace t
        JOIN public.%1$I s
          ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
         AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
        WHERE t.erasure_id = $1
        LIMIT $2
      ), done AS (
        DELETE FROM public.%1$I s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
      SELECT count(*) FROM done$q$, v_tbl) INTO v_done USING p_id, v_left;
    IF v_tbl = 'span_text' THEN v_text := v_done; ELSE v_proj := v_done; END IF;
    v_left := v_left - v_done;
  END LOOP;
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
$fn$;

ALTER FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer, p_keys text[]) OWNER TO ctxflow_purger;

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text, p_keys text[]) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text, p_keys text[]) TO ctxflow_app;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer, p_keys text[]) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer, p_keys text[]) TO ctxflow_app;
RESET ROLE;

REVOKE ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text, p_keys text[]) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text, p_keys text[]) TO ctxflow_app;
GRANT ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text, p_keys text[]) TO ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text, p_keys text[]) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text, p_keys text[]) TO ctxflow_app;
GRANT ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text, p_keys text[]) TO ctxflow_purger;

-- Only its owner may drop a function when ctxflow does not own the schema (managed Postgres).
SET LOCAL ROLE ctxflow_purger;
DROP FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text);
DROP FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer);
RESET ROLE;
DROP FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text);
DROP FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text);
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd
