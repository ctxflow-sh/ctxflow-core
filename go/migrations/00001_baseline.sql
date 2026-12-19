-- +goose Up
-- +goose StatementBegin
-- ctxflow baseline: the schema of the 0.6 release. Do not edit.
-- The roles (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger) are cluster-level
-- and are not created here: run docker/initdb/01-roles.sh (bootstrap-roles) first. Run this as the owner role ctxflow.

DO $$
DECLARE r text;
BEGIN
  IF current_user <> 'ctxflow' THEN
    RAISE EXCEPTION 'the baseline must run as the owner role ctxflow, not %', current_user;
  END IF;
  FOREACH r IN ARRAY ARRAY['ctxflow_app', 'ctxflow_key_resolver', 'ctxflow_chain_scanner', 'ctxflow_purger'] LOOP
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = r) THEN
      RAISE EXCEPTION 'role % does not exist: run docker/initdb/01-roles.sh (bootstrap-roles) first', r;
    END IF;
  END LOOP;
END $$;

SELECT pg_catalog.set_config('search_path', '', true);
SET LOCAL check_function_bodies = false;

-- Needed to hand each SECURITY DEFINER function to its owner role; revoked at the end.
GRANT CREATE ON SCHEMA public TO ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger;

--
-- Name: licensing; Type: SCHEMA; Schema: -
--

CREATE SCHEMA licensing;

--
-- Name: confidence; Type: TYPE; Schema: public
--

CREATE TYPE public.confidence AS ENUM (
    'verified',
    'declared',
    'observed',
    'unresolved'
);

--
-- Name: ctxflow_cancel_deletion(text, text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_cancel_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text) RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_now timestamptz := now();
  v_at timestamptz;
  v_deleted timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_cancel_deletion: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  -- Lock order: organization or project, then environment (as the deletion).
  IF p_scope = 'environment' THEN
    SELECT p.deleted_at INTO v_deleted FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project FOR SHARE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF v_deleted IS NOT NULL THEN RETURN 'parent_deleted'; END IF;
    -- The lock is taken: a purge step waits for it and then sees `deleted_at` null.
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR EXISTS (SELECT 1 FROM public.purge_audit a
                  WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.scope = 'environment'
                    AND a.environment_id = p_environment AND a.purged_at >= v_at)
       OR public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_at) THEN
      RETURN 'purge_started';
    END IF;
    UPDATE public.environment e SET deleted_at = NULL
      WHERE e.tenant_id = p_tenant AND e.id = p_environment;
    UPDATE public.api_key k SET revoked_at = NULL
      WHERE k.tenant_id = p_tenant AND k.environment_id = p_environment AND k.revoked_at = v_at;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN 'parent_deleted';
    END IF;
    -- Lock the environments of this deletion before the clock check (project, then environment,
    -- as ctxflow_mark_deleted): a purge step of one of them that started at the end of the grace
    -- period either committed already (and its `purged` row shows below) or waits for this restore.
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at = v_at FOR NO KEY UPDATE;
    -- Past the grace period the purge may run (the project row lock is held, so a step waits).
    -- A `purged` row of this deletion is a safety net: an earlier, unrelated purge does not count.
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR public.ctxflow_deletion_purged(p_tenant, p_project, v_at)
       OR public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_at) THEN
      RETURN 'purge_started';
    END IF;
    UPDATE public.project p SET deleted_at = NULL WHERE p.tenant_id = p_tenant AND p.id = p_project;
    UPDATE public.environment e SET deleted_at = NULL
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at = v_at;
    UPDATE public.api_key k SET revoked_at = NULL
      WHERE k.tenant_id = p_tenant AND k.project_id = p_project AND k.revoked_at = v_at;
  ELSIF p_scope = 'organization' THEN
    -- The organization row first (the `member_keep_owner` trigger locks it before a role change),
    -- then the owner check, so the role cannot change between the check and the restore. Owner
    -- only (the roles may be comma-separated). A missing organization also answers `forbidden`.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR NO KEY UPDATE;
    IF p_cancelled_by IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_cancelled_by
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN 'forbidden';
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    -- Lock the projects, then the environments, of this deletion before the clock check (see above).
    PERFORM 1 FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.deleted_at = v_at FOR NO KEY UPDATE;
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.deleted_at = v_at FOR NO KEY UPDATE;
    IF v_at <= clock_timestamp() - public.ctxflow_purge_grace()
       OR public.ctxflow_deletion_purged(p_tenant, NULL, v_at)
       OR public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_at) THEN
      RETURN 'purge_started';
    END IF;
    DELETE FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    UPDATE public.project p SET deleted_at = NULL WHERE p.tenant_id = p_tenant AND p.deleted_at = v_at;
    UPDATE public.environment e SET deleted_at = NULL WHERE e.tenant_id = p_tenant AND e.deleted_at = v_at;
    UPDATE public.api_key k SET revoked_at = NULL WHERE k.tenant_id = p_tenant AND k.revoked_at = v_at;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'cancelled', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_cancelled_by, v_now);
  RETURN 'restored';
END
$$;

ALTER FUNCTION public.ctxflow_cancel_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_deletion_expedited(text, text, text, text, timestamp with time zone); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_deletion_expedited(p_scope text, p_tenant text, p_project text, p_environment text, p_since timestamp with time zone) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.purge_audit a
    WHERE a.tenant_id = p_tenant AND a.event = 'expedited' AND a.requested_at >= p_since
      AND (a.scope = 'organization'
           OR (p_scope IN ('environment', 'project') AND a.scope = 'project' AND a.project_id = p_project)
           OR (p_scope = 'environment' AND a.scope = 'environment' AND a.environment_id = p_environment))
  )
$$;

ALTER FUNCTION public.ctxflow_deletion_expedited(p_scope text, p_tenant text, p_project text, p_environment text, p_since timestamp with time zone) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_deletion_purged(text, text, timestamp with time zone); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_deletion_purged(p_tenant text, p_project text, p_since timestamp with time zone) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.purge_audit a
    WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.purged_at >= p_since
      AND CASE WHEN p_project IS NULL THEN a.scope IN ('environment', 'project', 'organization')
               ELSE a.scope IN ('environment', 'project') AND a.project_id = p_project END
      AND NOT EXISTS (
        SELECT 1 FROM public.purge_audit r
        WHERE r.tenant_id = p_tenant AND r.event = 'requested' AND r.requested_at < p_since
          -- A delete that was cancelled later (then deleted again) is not an independent one.
          AND NOT EXISTS (SELECT 1 FROM public.purge_audit c
                          WHERE c.tenant_id = p_tenant AND c.event = 'cancelled' AND c.scope = r.scope
                            AND c.requested_at > r.requested_at
                            AND c.project_id IS NOT DISTINCT FROM r.project_id
                            AND c.environment_id IS NOT DISTINCT FROM r.environment_id)
          AND ((r.scope = 'environment' AND a.scope = 'environment' AND r.environment_id = a.environment_id)
               OR (p_project IS NULL AND r.scope = 'project' AND a.scope IN ('environment', 'project')
                   AND r.project_id = a.project_id)))
  )
$$;

ALTER FUNCTION public.ctxflow_deletion_purged(p_tenant text, p_project text, p_since timestamp with time zone) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_end_user_trace_follow(); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_end_user_trace_follow() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
BEGIN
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
    WHERE public.ctxflow_trace_names_user(m.tenant_id, m.project_id, m.environment_id, m.trace_id, m.user_ref)
    ON CONFLICT DO NOTHING;
  RETURN NULL;
END
$$;

ALTER FUNCTION public.ctxflow_end_user_trace_follow() OWNER TO ctxflow_purger;

--
-- Name: ctxflow_end_user_trace_trim(text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text) RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_floor bigint;
  n integer;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_end_user_trace_trim: the chain is not the one of the transaction';
  END IF;
  SELECT f.seq INTO v_floor FROM public.evidence_chain_floor f
    WHERE f.tenant_id = p_tenant AND f.project_id = p_project AND f.environment_id = p_env;
  IF v_floor IS NULL THEN
    RETURN 0;
  END IF;
  DELETE FROM public.end_user_trace u
  WHERE u.tenant_id = p_tenant AND u.project_id = p_project AND u.environment_id = p_env
    AND u.first_seq <= v_floor
    AND NOT EXISTS (
      SELECT 1 FROM public.evidence_event e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_env
        AND e.trace_id = u.trace_id AND e.seq > v_floor);
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END
$$;

ALTER FUNCTION public.ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_end_user_traces(text, text, text, text); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text) RETURNS SETOF text
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT t.trace_id
  FROM public.end_user_trace t
  WHERE t.tenant_id = p_tenant AND t.project_id = p_project AND t.user_ref = p_user
    AND t.environment_id = p_env
    AND public.ctxflow_trace_names_user(p_tenant, p_project, p_env, t.trace_id, p_user)
$$;

--
-- Name: ctxflow_erasure_cancel(text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text) RETURNS TABLE(environment_id text)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_id text;
  v_at timestamptz;
  v_started boolean;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_erasure_cancel: not the tenant or project of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_by IS NULL OR NOT EXISTS (SELECT 1 FROM public.member m
                                 WHERE m.organization_id = p_tenant AND m.user_id = p_by) THEN
    RAISE EXCEPTION 'ctxflow_erasure_cancel: not a member of the organization'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  SELECT x.id, x.requested_at, x.counts ? 'scanned' INTO v_id, v_at, v_started FROM public.end_user_erasure x
    WHERE x.tenant_id = p_tenant AND x.project_id = p_project
      AND x.user_ref = p_user AND x.status = 'pending'
    FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'no pending erasure for this user' USING ERRCODE = 'no_data_found';
  END IF;
  IF v_started OR v_at <= clock_timestamp() - public.ctxflow_purge_grace() THEN
    RAISE EXCEPTION 'the grace period is over' USING ERRCODE = 'object_not_in_prerequisite_state';
  END IF;
  RETURN QUERY SELECT DISTINCT t.environment_id FROM public.end_user_erasure_trace t
    WHERE t.erasure_id = v_id ORDER BY 1;
  DELETE FROM public.end_user_erasure_trace t WHERE t.erasure_id = v_id;
  UPDATE public.end_user_erasure x
    SET status = 'cancelled', user_ref = NULL, cancelled_at = now(), cancelled_by = p_by
    WHERE x.id = v_id;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'cancelled', 'end_user', p_tenant, p_project, p_by, now());
END
$$;

ALTER FUNCTION public.ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_erasure_due(integer); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_erasure_due(p_limit integer) RETURNS TABLE(id text, tenant_id text, project_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT x.id, x.tenant_id, x.project_id
  FROM public.end_user_erasure x
  WHERE x.status = 'pending' AND x.requested_at <= now() - public.ctxflow_purge_grace()
  ORDER BY x.requested_at, x.id
  LIMIT p_limit
$$;

ALTER FUNCTION public.ctxflow_erasure_due(p_limit integer) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_erasure_finish(text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_erasure_finish(p_id text) RETURNS boolean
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
       WHERE t.erasure_id = p_id) THEN
    RETURN false;
  END IF;
  SELECT count(*) INTO v_traces FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id;
  v_counts := jsonb_build_object(
    'traces', v_traces,
    'spans', coalesce((v_x.counts ->> 'tombstoned')::bigint, 0),
    'text', coalesce((v_x.counts ->> 'text')::bigint, 0));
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

ALTER FUNCTION public.ctxflow_erasure_finish(p_id text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_erasure_request(text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text) RETURNS TABLE(erasure_id text, environment_id text, traces bigint, spans bigint)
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
  IF v_total = 0 THEN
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
$$;

ALTER FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_erasure_step(text, integer); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer) RETURNS TABLE(rows_done bigint, complete boolean, environment_ids text[])
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_batch bigint := least(greatest(coalesce(p_batch, 1000), 1), 10000);
  v_x public.end_user_erasure%ROWTYPE;
  v_spans bigint;
  v_text bigint := 0;
  v_proj bigint := 0;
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
  UPDATE public.end_user_erasure x
    SET counts = x.counts
      || jsonb_build_object('tombstoned', coalesce((x.counts ->> 'tombstoned')::bigint, 0) + v_spans)
      || jsonb_build_object('text', coalesce((x.counts ->> 'text')::bigint, 0) + v_text)
    WHERE x.id = p_id;
  rows_done := v_spans + v_text + v_proj;
  complete := v_left > 0;
  environment_ids := CASE WHEN complete THEN
    (SELECT coalesce(array_agg(DISTINCT t.environment_id), ARRAY[]::text[])
     FROM public.end_user_erasure_trace t WHERE t.erasure_id = p_id)
    ELSE ARRAY[]::text[] END;
  RETURN NEXT;
END
$$;

ALTER FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_evidence_event_guard(); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.ctxflow_evidence_event_guard() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO ''
    AS $$
BEGIN
  -- `current_user` is the owner of the SECURITY DEFINER function that runs the UPDATE.
  IF current_user <> 'ctxflow_purger' THEN
    RAISE EXCEPTION 'evidence_event is append-only' USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF OLD.redacted_at IS NOT NULL OR NEW.redacted_at IS NULL OR OLD.kind <> 'span'
     OR NEW.trace_id IS NOT NULL OR NEW.span_id IS NOT NULL OR NEW.event_time IS NOT NULL
     OR NEW.payload IS DISTINCT FROM '{"redacted": true}'::jsonb
     OR ROW(NEW.id, NEW.tenant_id, NEW.project_id, NEW.environment_id, NEW.seq, NEW.kind,
            NEW.received_at, NEW.content_hash, NEW.hash, NEW.prev_hash)
        IS DISTINCT FROM
        ROW(OLD.id, OLD.tenant_id, OLD.project_id, OLD.environment_id, OLD.seq, OLD.kind,
            OLD.received_at, OLD.content_hash, OLD.hash, OLD.prev_hash)
  THEN
    RAISE EXCEPTION 'evidence_event allows only the tombstone transition of a span row'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END
$$;

--
-- Name: ctxflow_expedite_deletion(text, text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_expedite_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text) RETURNS text
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_at timestamptz;
  v_deleted timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_expedite_deletion: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  -- The same lock order as ctxflow_cancel_deletion: organization or project, then environment.
  IF p_scope = 'environment' THEN
    SELECT p.deleted_at INTO v_deleted FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project FOR SHARE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('environment', p_tenant, p_project, p_environment, v_at) THEN
      RETURN 'expedited';
    END IF;
    IF v_deleted IS NOT NULL THEN RETURN 'parent_deleted'; END IF;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL FOR NO KEY UPDATE;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('project', p_tenant, p_project, NULL, v_at) THEN
      RETURN 'expedited';
    END IF;
    IF EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN 'parent_deleted';
    END IF;
  ELSIF p_scope = 'organization' THEN
    -- The organization row first (the `member_keep_owner` trigger locks it before a role change),
    -- then the checks of the user. An organization that is gone, or that the user is not a member of,
    -- answers `not_pending` (404): a repeated request after the purge, and a stranger, learn nothing
    -- about the organization. Only a member who is not an owner gets `forbidden`.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR NO KEY UPDATE;
    IF p_expedited_by IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_expedited_by) THEN
      RETURN 'not_pending';
    END IF;
    IF NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_expedited_by
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN 'forbidden';
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
    IF NOT FOUND THEN RETURN 'not_pending'; END IF;
    IF public.ctxflow_deletion_expedited('organization', p_tenant, NULL, NULL, v_at) THEN
      RETURN 'expedited';
    END IF;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  -- clock_timestamp(): the row must be later than the `deleted_at` it covers, which may have
  -- committed after this transaction began.
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'expedited', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_expedited_by, clock_timestamp());
  RETURN 'expedited';
END
$$;

ALTER FUNCTION public.ctxflow_expedite_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_last_ingest(); Type: FUNCTION; Schema: public; Owner: ctxflow_chain_scanner
--

CREATE FUNCTION public.ctxflow_last_ingest() RETURNS timestamp with time zone
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT e.received_at FROM public.evidence_event e ORDER BY e.id DESC LIMIT 1
$$;

ALTER FUNCTION public.ctxflow_last_ingest() OWNER TO ctxflow_chain_scanner;

--
-- Name: ctxflow_ledger_trim(text, text, text, bigint, integer); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer) RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  days integer;
  cutoff timestamptz;
  n integer;
  too_new integer;
  last_seq bigint;
  last_hash text;
  last_at timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '')
     OR p_project IS DISTINCT FROM nullif(current_setting('app.project_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: the chain is not the one of the transaction';
  END IF;
  IF p_limit < 1 OR p_limit > 10000 THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: p_limit must be between 1 and 10000';
  END IF;
  SELECT e.ledger_retention_days INTO days
  FROM public.environment e
  WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_env;
  IF days IS NULL THEN
    RETURN 0;
  END IF;
  cutoff := date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => days)) AT TIME ZONE 'UTC';
  SELECT count(*), count(*) FILTER (WHERE b.received_at >= cutoff), max(b.seq)
  INTO n, too_new, last_seq
  FROM (
    SELECT v.seq, v.received_at
    FROM public.evidence_event v
    WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env
      AND v.seq <= p_upto
    ORDER BY v.seq
    LIMIT p_limit
  ) b;
  IF n = 0 THEN
    RETURN 0;
  END IF;
  IF too_new > 0 THEN
    RAISE EXCEPTION 'ctxflow_ledger_trim: events newer than the retention cut';
  END IF;
  SELECT v.hash, v.received_at INTO last_hash, last_at
  FROM public.evidence_event v
  WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env AND v.seq = last_seq;
  INSERT INTO public.evidence_chain_floor AS f (tenant_id, project_id, environment_id, seq, hash, received_at, cut_at)
  VALUES (p_tenant, p_project, p_env, last_seq, last_hash, last_at, now())
  ON CONFLICT (tenant_id, project_id, environment_id) DO UPDATE
    SET seq = excluded.seq, hash = excluded.hash, received_at = excluded.received_at, cut_at = excluded.cut_at
    WHERE f.seq < excluded.seq;
  DELETE FROM public.evidence_event v
  WHERE v.tenant_id = p_tenant AND v.project_id = p_project AND v.environment_id = p_env
    AND v.seq <= last_seq;
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END
$$;

ALTER FUNCTION public.ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_mark_deleted(text, text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_mark_deleted(p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text) RETURNS timestamp with time zone
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_now timestamptz := now();
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_mark_deleted: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    PERFORM 1 FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    UPDATE public.environment e SET deleted_at = v_now
      WHERE e.tenant_id = p_tenant AND e.id = p_environment;
    UPDATE public.api_key k SET revoked_at = v_now
      WHERE k.tenant_id = p_tenant AND k.environment_id = p_environment AND k.revoked_at IS NULL;
  ELSIF p_scope = 'project' THEN
    PERFORM 1 FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NULL FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    UPDATE public.project p SET deleted_at = v_now WHERE p.tenant_id = p_tenant AND p.id = p_project;
    UPDATE public.environment e SET deleted_at = coalesce(e.deleted_at, v_now)
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project;
    UPDATE public.api_key k SET revoked_at = v_now
      WHERE k.tenant_id = p_tenant AND k.project_id = p_project AND k.revoked_at IS NULL;
  ELSIF p_scope = 'organization' THEN
    -- Waits for a project insert that holds FOR SHARE on the row; later inserts see the marker.
    PERFORM 1 FROM public.organization o WHERE o.id = p_tenant FOR UPDATE;
    IF NOT FOUND OR EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) THEN
      RETURN NULL;
    END IF;
    INSERT INTO public.organization_deletion (tenant_id, requested_at, requested_by)
      VALUES (p_tenant, v_now, p_requested_by);
    UPDATE public.project p SET deleted_at = coalesce(p.deleted_at, v_now) WHERE p.tenant_id = p_tenant;
    UPDATE public.environment e SET deleted_at = coalesce(e.deleted_at, v_now) WHERE e.tenant_id = p_tenant;
    UPDATE public.api_key k SET revoked_at = v_now WHERE k.tenant_id = p_tenant AND k.revoked_at IS NULL;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  INSERT INTO public.purge_audit
    (id, event, scope, tenant_id, project_id, environment_id, requested_by, requested_at)
  VALUES
    (gen_random_uuid()::text, 'requested', p_scope, p_tenant,
     CASE WHEN p_scope = 'organization' THEN NULL ELSE p_project END,
     CASE WHEN p_scope = 'environment' THEN p_environment END, p_requested_by, v_now);
  RETURN v_now;
END
$$;

ALTER FUNCTION public.ctxflow_mark_deleted(p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_member_keep_owner(); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.ctxflow_member_keep_owner() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'public'
    AS $$
BEGIN
  -- Row locks taken by the statement itself are not enough: lock the organization first.
  PERFORM 1 FROM public.organization WHERE id = OLD.organization_id FOR UPDATE;
  -- The organization is gone (cascade delete of the whole organization): nothing to protect.
  IF NOT FOUND THEN
    RETURN NULL;
  END IF;
  -- Marked deleted (its row stays until the purge): the members go with the account or the purge.
  IF public.ctxflow_organization_deleted(OLD.organization_id) THEN
    RETURN NULL;
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM public.member m
    WHERE m.organization_id = OLD.organization_id
      AND 'owner' = ANY (string_to_array(m.role, ','))
  ) THEN
    RAISE EXCEPTION 'ctxflow_last_owner: an organization needs at least one owner'
      USING ERRCODE = '23514', CONSTRAINT = 'member_keep_owner';
  END IF;
  RETURN NULL;
END;
$$;

--
-- Name: ctxflow_organization_deleted(text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_organization_deleted(p_tenant text) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$ SELECT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant) $$;

ALTER FUNCTION public.ctxflow_organization_deleted(p_tenant text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_pending_deletions(text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text) RETURNS TABLE(id text, name text, deleted_at timestamp with time zone, purging boolean)
    LANGUAGE plpgsql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_pending_deletions: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    RETURN QUERY
      SELECT s.id, s.name, s.deleted_at, s.purging FROM (
        SELECT e.id, e.name, e.deleted_at,
               public.ctxflow_deletion_expedited('environment', p_tenant, p_project, e.id, e.deleted_at) AS purging
        FROM public.environment e
        WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.deleted_at IS NOT NULL
      ) s
      WHERE s.purging
         OR (s.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
             AND NOT EXISTS (SELECT 1 FROM public.purge_audit a
                             WHERE a.tenant_id = p_tenant AND a.event = 'purged' AND a.scope = 'environment'
                               AND a.environment_id = s.id AND a.purged_at >= s.deleted_at))
      ORDER BY s.deleted_at DESC, s.id;
  ELSIF p_scope = 'project' THEN
    RETURN QUERY
      SELECT s.id, s.name, s.deleted_at, s.purging FROM (
        SELECT p.id, p.name, p.deleted_at,
               public.ctxflow_deletion_expedited('project', p_tenant, p.id, NULL, p.deleted_at) AS purging
        FROM public.project p
        WHERE p.tenant_id = p_tenant AND p.deleted_at IS NOT NULL
          AND NOT EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = p_tenant)
      ) s
      WHERE s.purging
         OR (s.deleted_at > clock_timestamp() - public.ctxflow_purge_grace()
             AND NOT public.ctxflow_deletion_purged(p_tenant, s.id, s.deleted_at))
      ORDER BY s.deleted_at DESC, s.id;
  ELSE
    RAISE EXCEPTION 'ctxflow_pending_deletions: scope must be environment or project';
  END IF;
END
$$;

ALTER FUNCTION public.ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_pending_impact(text, text, text, text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_pending_impact(p_scope text, p_tenant text, p_project text, p_environment text, p_user text) RETURNS TABLE(status text, projects bigint, environments bigint, spans numeric, active_keys bigint, last_ingest timestamp with time zone)
    LANGUAGE plpgsql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_at timestamptz;
BEGIN
  IF p_tenant IS DISTINCT FROM nullif(current_setting('app.tenant_id', true), '') THEN
    RAISE EXCEPTION 'ctxflow_pending_impact: tenant is not the one of the transaction'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF p_scope = 'environment' THEN
    SELECT e.deleted_at INTO v_at FROM public.environment e
      WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.id = p_environment
        AND e.deleted_at IS NOT NULL;
  ELSIF p_scope = 'project' THEN
    SELECT p.deleted_at INTO v_at FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL;
  ELSIF p_scope = 'organization' THEN
    IF p_user IS NULL OR NOT EXISTS (
         SELECT 1 FROM public.member m WHERE m.organization_id = p_tenant AND m.user_id = p_user) THEN
      RETURN QUERY SELECT 'not_pending'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
      RETURN;
    END IF;
    IF NOT EXISTS (
         SELECT 1 FROM public.member m
         WHERE m.organization_id = p_tenant AND m.user_id = p_user
           AND 'owner' = ANY (string_to_array(m.role, ','))) THEN
      RETURN QUERY SELECT 'forbidden'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
      RETURN;
    END IF;
    SELECT o.requested_at INTO v_at FROM public.organization_deletion o WHERE o.tenant_id = p_tenant;
  ELSE
    RAISE EXCEPTION 'unknown purge scope %', p_scope;
  END IF;
  IF v_at IS NULL THEN
    RETURN QUERY SELECT 'not_pending'::text, NULL::bigint, NULL::bigint, NULL::numeric, NULL::bigint, NULL::timestamptz;
    RETURN;
  END IF;
  RETURN QUERY
  WITH env AS (
    SELECT e.tenant_id, e.project_id, e.id FROM public.environment e
    WHERE e.tenant_id = p_tenant AND e.deleted_at IS NOT NULL
      AND (p_scope = 'organization' OR e.project_id = p_project)
      AND (p_scope <> 'environment' OR e.id = p_environment)
  )
  SELECT 'ok'::text,
    CASE WHEN p_scope = 'organization'
         THEN (SELECT count(*) FROM public.project p WHERE p.tenant_id = p_tenant AND p.deleted_at IS NOT NULL) END,
    CASE WHEN p_scope = 'environment' THEN NULL ELSE (SELECT count(*) FROM env) END,
    (SELECT coalesce(sum(h.seq), 0) FROM public.evidence_chain_head h
       JOIN env e ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id),
    (SELECT count(*) FROM public.api_key k
       JOIN env e ON e.tenant_id = k.tenant_id AND e.project_id = k.project_id AND e.id = k.environment_id
       WHERE k.revoked_at = v_at),
    (SELECT max((SELECT ev.received_at FROM public.evidence_event ev
                 WHERE ev.tenant_id = h.tenant_id AND ev.project_id = h.project_id
                   AND ev.environment_id = h.environment_id AND ev.seq = h.seq))
       FROM public.evidence_chain_head h
       JOIN env e ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id);
END
$$;

ALTER FUNCTION public.ctxflow_pending_impact(p_scope text, p_tenant text, p_project text, p_environment text, p_user text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_pending_organizations(text); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_pending_organizations(p_user text) RETURNS TABLE(id text, name text, requested_at timestamp with time zone, purging boolean)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT s.id, s.name, s.requested_at, s.purging FROM (
    SELECT o.id, o.name, d.requested_at, d.tenant_id,
           public.ctxflow_deletion_expedited('organization', d.tenant_id, NULL, NULL, d.requested_at) AS purging
    FROM public.member m
    JOIN public.organization_deletion d ON d.tenant_id = m.organization_id
    JOIN public.organization o ON o.id = m.organization_id
    WHERE m.user_id = p_user AND 'owner' = ANY (string_to_array(m.role, ','))
  ) s
  WHERE s.purging
     OR (s.requested_at > clock_timestamp() - public.ctxflow_purge_grace()
         AND NOT public.ctxflow_deletion_purged(s.tenant_id, NULL, s.requested_at))
  ORDER BY s.requested_at DESC, s.id
$$;

ALTER FUNCTION public.ctxflow_pending_organizations(p_user text) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_purge_due(integer); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_purge_due(p_limit integer) RETURNS TABLE(scope text, tenant_id text, project_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT x.scope, x.tenant_id, x.project_id, x.environment_id
  FROM (
  SELECT d.*, public.ctxflow_deletion_expedited(d.scope, d.tenant_id, d.project_id, d.environment_id, d.since) AS expedited
  FROM (
    SELECT 1 AS ord, 'environment'::text AS scope, e.tenant_id, e.project_id::text AS project_id,
           e.id::text AS environment_id, e.deleted_at AS since
    FROM public.environment e
    WHERE e.deleted_at IS NOT NULL
    UNION ALL
    SELECT 2, 'project'::text, p.tenant_id, p.id, NULL::text, p.deleted_at
    FROM public.project p
    WHERE p.deleted_at IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id)
    UNION ALL
    SELECT 3, 'organization'::text, o.tenant_id, NULL::text, NULL::text, o.requested_at
    FROM public.organization_deletion o
    WHERE NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = o.tenant_id)
  ) d
  ) x
  WHERE x.since <= now() - public.ctxflow_purge_grace() OR x.expedited
  ORDER BY x.expedited DESC, x.ord, x.since, x.tenant_id, x.project_id, x.environment_id
  LIMIT p_limit
$$;

ALTER FUNCTION public.ctxflow_purge_due(p_limit integer) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_purge_grace(); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.ctxflow_purge_grace() RETURNS interval
    LANGUAGE sql IMMUTABLE
    SET search_path TO ''
    AS $$ SELECT interval '7 days' $$;

--
-- Name: ctxflow_purge_step(text, text, text, text, integer); Type: FUNCTION; Schema: public; Owner: ctxflow_purger
--

CREATE FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer) RETURNS TABLE(rows_deleted bigint, finished boolean)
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
    DELETE FROM public.project p
      WHERE p.tenant_id = p_tenant AND p.id = p_project AND p.deleted_at IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM public.environment e WHERE e.tenant_id = p.tenant_id AND e.project_id = p.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"project": 1}';
      v_total := 1;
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
    DELETE FROM public.organization g
      WHERE g.id = p_tenant
        AND EXISTS (SELECT 1 FROM public.organization_deletion o WHERE o.tenant_id = g.id)
        AND NOT EXISTS (SELECT 1 FROM public.project p WHERE p.tenant_id = g.id);
    v_done := FOUND;
    IF v_done THEN
      v_counts := '{"organization": 1}';
      v_total := 1;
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

ALTER FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer) OWNER TO ctxflow_purger;

--
-- Name: ctxflow_record_api_key_rejection(text, text); Type: FUNCTION; Schema: public; Owner: ctxflow_key_resolver
--

CREATE FUNCTION public.ctxflow_record_api_key_rejection(p_hash text, p_prefix text) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO ''
    AS $$
  UPDATE public.api_key k
  SET last_rejected_at = now(),
      last_rejection_reason = CASE WHEN k.hash = p_hash THEN 'revoked' ELSE 'wrong_secret' END
  WHERE ((k.hash = p_hash AND k.revoked_at IS NOT NULL)
         -- a prefix is attributable only when it names exactly one key: never mark other tenants' rows
         OR (k.hash <> p_hash AND k.prefix = p_prefix
             AND (SELECT count(*) FROM public.api_key o WHERE o.prefix = p_prefix) = 1))
    AND (k.last_rejected_at IS NULL OR k.last_rejected_at < now() - interval '1 minute')
$$;

ALTER FUNCTION public.ctxflow_record_api_key_rejection(p_hash text, p_prefix text) OWNER TO ctxflow_key_resolver;

--
-- Name: ctxflow_resolve_api_key(text); Type: FUNCTION; Schema: public; Owner: ctxflow_key_resolver
--

CREATE FUNCTION public.ctxflow_resolve_api_key(p_hash text) RETURNS TABLE(key_id text, tenant_id text, project_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT k.id, k.tenant_id, k.project_id, k.environment_id
  FROM public.api_key k
  JOIN public.environment e
    ON e.tenant_id = k.tenant_id AND e.project_id = k.project_id AND e.id = k.environment_id
  WHERE k.hash = p_hash AND k.revoked_at IS NULL AND e.deleted_at IS NULL
$$;

ALTER FUNCTION public.ctxflow_resolve_api_key(p_hash text) OWNER TO ctxflow_key_resolver;

--
-- Name: ctxflow_span_rebuild_chains(text, boolean, text, text, integer); Type: FUNCTION; Schema: public; Owner: ctxflow_chain_scanner
--

CREATE FUNCTION public.ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer) RETURNS TABLE(tenant_id text, project_id text, environment_id text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO ''
    AS $$
  SELECT h.tenant_id, h.project_id, h.environment_id
  FROM public.evidence_chain_head h
  JOIN public.environment e
    ON e.tenant_id = h.tenant_id AND e.project_id = h.project_id AND e.id = h.environment_id
  LEFT JOIN public.span_rebuild_cursor c
    ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
  WHERE h.seq > 0
    AND e.deleted_at IS NULL
    AND (p_project IS NULL OR h.project_id = p_project)
    AND (p_environment IS NULL OR h.environment_id = p_environment)
    AND (p_all
      OR c.tenant_id IS NULL
      OR c.last_seq < h.seq
      OR c.rebuild_seq IS NOT NULL
      OR c.projection_tag IS DISTINCT FROM p_tag)
  ORDER BY h.tenant_id, h.project_id, h.environment_id
  LIMIT p_limit
$$;

ALTER FUNCTION public.ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer) OWNER TO ctxflow_chain_scanner;

--
-- Name: ctxflow_trace_names_user(text, text, text, text, text); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO ''
    AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.evidence_event e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_env
      AND e.trace_id = p_trace AND e.kind = 'span' AND e.redacted_at IS NULL
      AND EXISTS (
        SELECT 1 FROM unnest(ARRAY[
          'ctxflow.end_user.id',
          'enduser.id',
          'langfuse.user.id',
          'traceloop.association.properties.user_id',
          'user.id'
        ]) AS k(key)
        WHERE e.payload -> 'span' -> 'attributes' @>
          jsonb_build_array(jsonb_build_object('key', k.key, 'value', jsonb_build_object('stringValue', p_user))))
  )
$$;

--
-- Name: evidence_chain_head_guard(); Type: FUNCTION; Schema: public
--

CREATE FUNCTION public.evidence_chain_head_guard() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO ''
    AS $$
DECLARE
  last_seq bigint;
  last_hash text;
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.seq <> 0 OR NEW.hash IS NOT NULL THEN
      RAISE EXCEPTION 'evidence_chain_head: a new head must start at seq 0 with no hash';
    END IF;
    RETURN NEW;
  END IF;
  IF (NEW.tenant_id, NEW.project_id, NEW.environment_id) IS DISTINCT FROM (OLD.tenant_id, OLD.project_id, OLD.environment_id) THEN
    RAISE EXCEPTION 'evidence_chain_head: the chain key cannot change';
  END IF;
  SELECT e.seq, e.hash INTO last_seq, last_hash
  FROM public.evidence_event e
  WHERE e.tenant_id = NEW.tenant_id AND e.project_id = NEW.project_id AND e.environment_id = NEW.environment_id
  ORDER BY e.seq DESC LIMIT 1;
  IF NEW.seq <= OLD.seq OR NEW.seq IS DISTINCT FROM last_seq OR NEW.hash IS DISTINCT FROM last_hash THEN
    RAISE EXCEPTION 'evidence_chain_head: head must move forward to the last event of the chain';
  END IF;
  RETURN NEW;
END
$$;

--
-- Name: instance; Type: TABLE; Schema: licensing
--

CREATE TABLE licensing.instance (
    singleton boolean DEFAULT true NOT NULL,
    id text NOT NULL,
    max_seen_now bigint DEFAULT 0 NOT NULL,
    lock_until timestamp with time zone,
    lock_owner text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_attempt_at timestamp with time zone,
    clock_skew_seconds integer,
    CONSTRAINT instance_singleton_ck CHECK (singleton)
);

--
-- Name: instance_license; Type: TABLE; Schema: licensing
--

CREATE TABLE licensing.instance_license (
    singleton boolean DEFAULT true NOT NULL,
    cert_raw text NOT NULL,
    license_id text NOT NULL,
    iat bigint NOT NULL,
    renewal_token text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    last_renewed_at timestamp with time zone,
    CONSTRAINT instance_license_singleton_ck CHECK (singleton)
);

--
-- Name: license_iat_seen; Type: TABLE; Schema: licensing
--

CREATE TABLE licensing.license_iat_seen (
    license_id text NOT NULL,
    max_iat bigint NOT NULL
);

--
-- Name: org_license; Type: TABLE; Schema: licensing
--

CREATE TABLE licensing.org_license (
    org_id text NOT NULL,
    cert_raw text NOT NULL,
    license_id text NOT NULL,
    iat bigint NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY licensing.org_license FORCE ROW LEVEL SECURITY;

--
-- Name: account; Type: TABLE; Schema: public
--

CREATE TABLE public.account (
    id text NOT NULL,
    account_id text NOT NULL,
    provider_id text NOT NULL,
    user_id text NOT NULL,
    access_token text,
    refresh_token text,
    id_token text,
    access_token_expires_at timestamp with time zone,
    refresh_token_expires_at timestamp with time zone,
    scope text,
    password text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone NOT NULL
);

--
-- Name: api_key; Type: TABLE; Schema: public
--

CREATE TABLE public.api_key (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    name text NOT NULL,
    prefix text NOT NULL,
    hash text NOT NULL,
    created_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone,
    revoked_at timestamp with time zone,
    last_rejected_at timestamp with time zone,
    last_rejection_reason text,
    replaced_by_id text,
    CONSTRAINT api_key_last_rejection_reason_check CHECK (((last_rejection_reason IS NULL) OR (last_rejection_reason = ANY (ARRAY['revoked'::text, 'wrong_secret'::text]))))
);

ALTER TABLE ONLY public.api_key FORCE ROW LEVEL SECURITY;

--
-- Name: apikey; Type: TABLE; Schema: public
--

CREATE TABLE public.apikey (
    id text NOT NULL,
    config_id text DEFAULT 'default'::text NOT NULL,
    name text,
    start text,
    reference_id text NOT NULL,
    prefix text,
    key text NOT NULL,
    refill_interval integer,
    refill_amount integer,
    last_refill_at timestamp with time zone,
    enabled boolean DEFAULT true NOT NULL,
    rate_limit_enabled boolean DEFAULT true NOT NULL,
    rate_limit_time_window integer,
    rate_limit_max integer,
    request_count integer DEFAULT 0 NOT NULL,
    remaining integer,
    last_request timestamp with time zone,
    expires_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    permissions text,
    metadata text,
    rate_window_start timestamp with time zone,
    rate_prev_count integer DEFAULT 0 NOT NULL
);

--
-- Name: end_user_erasure; Type: TABLE; Schema: public
--

CREATE TABLE public.end_user_erasure (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    user_ref text,
    requested_by text,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    cancelled_at timestamp with time zone,
    cancelled_by text,
    done_at timestamp with time zone,
    counts jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT end_user_erasure_status_ck CHECK ((status = ANY (ARRAY['pending'::text, 'cancelled'::text, 'done'::text]))),
    CONSTRAINT end_user_erasure_user_ref_ck CHECK (((status = 'pending'::text) = (user_ref IS NOT NULL)))
);

ALTER TABLE ONLY public.end_user_erasure FORCE ROW LEVEL SECURITY;

--
-- Name: end_user_erasure_trace; Type: TABLE; Schema: public
--

CREATE TABLE public.end_user_erasure_trace (
    erasure_id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    trace_id text NOT NULL
);

ALTER TABLE ONLY public.end_user_erasure_trace FORCE ROW LEVEL SECURITY;

--
-- Name: end_user_trace; Type: TABLE; Schema: public
--

CREATE TABLE public.end_user_trace (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    user_ref text NOT NULL,
    trace_id text NOT NULL,
    first_seq bigint NOT NULL
);

ALTER TABLE ONLY public.end_user_trace FORCE ROW LEVEL SECURITY;

--
-- Name: environment; Type: TABLE; Schema: public
--

CREATE TABLE public.environment (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL,
    slug text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    ignored_attributes jsonb DEFAULT '{}'::jsonb NOT NULL,
    deleted_at timestamp with time zone,
    ledger_retention_days integer,
    CONSTRAINT environment_ignored_attributes_ck CHECK ((jsonb_typeof(ignored_attributes) = 'object'::text)),
    CONSTRAINT environment_ledger_retention_ck CHECK (((ledger_retention_days IS NULL) OR ((ledger_retention_days >= 1) AND (ledger_retention_days <= 3650))))
);

ALTER TABLE ONLY public.environment FORCE ROW LEVEL SECURITY;

--
-- Name: evidence_chain_floor; Type: TABLE; Schema: public
--

CREATE TABLE public.evidence_chain_floor (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    seq bigint NOT NULL,
    hash text NOT NULL,
    received_at timestamp with time zone NOT NULL,
    cut_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY public.evidence_chain_floor FORCE ROW LEVEL SECURITY;

--
-- Name: evidence_chain_head; Type: TABLE; Schema: public
--

CREATE TABLE public.evidence_chain_head (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    seq bigint NOT NULL,
    hash text
);

ALTER TABLE ONLY public.evidence_chain_head FORCE ROW LEVEL SECURITY;

--
-- Name: evidence_event; Type: TABLE; Schema: public
--

CREATE TABLE public.evidence_event (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    seq bigint NOT NULL,
    kind text NOT NULL,
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    event_time timestamp with time zone,
    trace_id text,
    span_id text,
    content_hash text NOT NULL,
    payload jsonb NOT NULL,
    hash text NOT NULL,
    prev_hash text,
    redacted_at timestamp with time zone
);

ALTER TABLE ONLY public.evidence_event FORCE ROW LEVEL SECURITY;

--
-- Name: evidence_event_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.evidence_event ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.evidence_event_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: invitation; Type: TABLE; Schema: public
--

CREATE TABLE public.invitation (
    id text NOT NULL,
    organization_id text NOT NULL,
    email text NOT NULL,
    role text,
    status text DEFAULT 'pending'::text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    inviter_id text NOT NULL
);

--
-- Name: jwks; Type: TABLE; Schema: public
--

CREATE TABLE public.jwks (
    id text NOT NULL,
    public_key text NOT NULL,
    private_key text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone,
    alg text,
    crv text
);

--
-- Name: limit_counter; Type: TABLE; Schema: public
--

CREATE TABLE public.limit_counter (
    tenant_id text NOT NULL,
    name text NOT NULL,
    period date NOT NULL,
    used bigint DEFAULT 0 NOT NULL
);

ALTER TABLE ONLY public.limit_counter FORCE ROW LEVEL SECURITY;

--
-- Name: member; Type: TABLE; Schema: public
--

CREATE TABLE public.member (
    id text NOT NULL,
    organization_id text NOT NULL,
    user_id text NOT NULL,
    role text DEFAULT 'member'::text NOT NULL,
    created_at timestamp with time zone NOT NULL
);

--
-- Name: oauth_access_token; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_access_token (
    id text NOT NULL,
    token text NOT NULL,
    client_id text NOT NULL,
    session_id text,
    user_id text,
    reference_id text,
    authorization_code_id text,
    resources text[],
    requested_user_info_claims text[],
    refresh_id text,
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone NOT NULL,
    revoked timestamp with time zone,
    confirmation jsonb,
    scopes text[] NOT NULL
);

--
-- Name: oauth_client; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_client (
    id text NOT NULL,
    client_id text NOT NULL,
    client_secret text,
    client_discovery_id text,
    disabled boolean DEFAULT false,
    skip_consent boolean,
    enable_end_session boolean,
    subject_type text,
    scopes text[],
    client_credentials_scopes text[],
    user_id text,
    created_at timestamp with time zone,
    updated_at timestamp with time zone,
    name text,
    uri text,
    icon text,
    contacts text[],
    tos text,
    policy text,
    software_id text,
    software_version text,
    software_statement text,
    redirect_uris text[] NOT NULL,
    post_logout_redirect_uris text[],
    backchannel_logout_uri text,
    backchannel_logout_session_required boolean,
    token_endpoint_auth_method text,
    application_type text,
    jwks text,
    jwks_uri text,
    grant_types text[],
    response_types text[],
    require_pkce boolean,
    dpop_bound_access_tokens boolean DEFAULT false,
    reference_id text,
    metadata jsonb
);

--
-- Name: oauth_client_assertion; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_client_assertion (
    id text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

--
-- Name: oauth_client_resource; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_client_resource (
    id text NOT NULL,
    client_id text NOT NULL,
    resource_id text NOT NULL,
    metadata jsonb,
    created_at timestamp with time zone
);

--
-- Name: oauth_consent; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_consent (
    id text NOT NULL,
    client_id text NOT NULL,
    user_id text,
    reference_id text,
    resources text[],
    requested_user_info_claims text[],
    scopes text[] NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL
);

--
-- Name: oauth_refresh_token; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_refresh_token (
    id text NOT NULL,
    token text NOT NULL,
    client_id text NOT NULL,
    session_id text,
    user_id text NOT NULL,
    reference_id text,
    authorization_code_id text,
    resources text[],
    requested_user_info_claims text[],
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone NOT NULL,
    revoked timestamp with time zone,
    rotated_at timestamp with time zone,
    rotation_replay_response text,
    rotation_replay_expires_at timestamp with time zone,
    auth_time timestamp with time zone,
    confirmation jsonb,
    scopes text[] NOT NULL
);

--
-- Name: oauth_resource; Type: TABLE; Schema: public
--

CREATE TABLE public.oauth_resource (
    id text NOT NULL,
    identifier text NOT NULL,
    name text NOT NULL,
    access_token_ttl integer,
    refresh_token_ttl integer,
    signing_algorithm text,
    signing_key_id text,
    allowed_scopes text[],
    custom_claims jsonb,
    dpop_bound_access_tokens_required boolean DEFAULT false,
    disabled boolean DEFAULT false,
    created_at timestamp with time zone,
    updated_at timestamp with time zone,
    policy_version integer DEFAULT 1,
    metadata jsonb
);

--
-- Name: organization; Type: TABLE; Schema: public
--

CREATE TABLE public.organization (
    id text NOT NULL,
    name text NOT NULL,
    slug text NOT NULL,
    logo text,
    created_at timestamp with time zone NOT NULL,
    metadata text
);

--
-- Name: organization_deletion; Type: TABLE; Schema: public
--

CREATE TABLE public.organization_deletion (
    tenant_id text NOT NULL,
    requested_at timestamp with time zone DEFAULT now() NOT NULL,
    requested_by text
);

ALTER TABLE ONLY public.organization_deletion FORCE ROW LEVEL SECURITY;

--
-- Name: project; Type: TABLE; Schema: public
--

CREATE TABLE public.project (
    id text NOT NULL,
    tenant_id text NOT NULL,
    name text NOT NULL,
    slug text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    store_text boolean DEFAULT true NOT NULL,
    text_retention_days integer DEFAULT 30 NOT NULL,
    deleted_at timestamp with time zone,
    kind text DEFAULT 'standard'::text NOT NULL,
    CONSTRAINT project_kind_ck CHECK ((kind = ANY (ARRAY['standard'::text, 'demo'::text]))),
    CONSTRAINT project_text_retention_ck CHECK (((text_retention_days >= 1) AND (text_retention_days <= 3650)))
);

ALTER TABLE ONLY public.project FORCE ROW LEVEL SECURITY;

--
-- Name: purge_audit; Type: TABLE; Schema: public
--

CREATE TABLE public.purge_audit (
    id text NOT NULL,
    event text NOT NULL,
    scope text NOT NULL,
    tenant_id text NOT NULL,
    project_id text,
    environment_id text,
    requested_by text,
    requested_at timestamp with time zone,
    purged_at timestamp with time zone,
    row_counts jsonb DEFAULT '{}'::jsonb NOT NULL,
    complete boolean DEFAULT false NOT NULL,
    CONSTRAINT purge_audit_event_ck CHECK ((event = ANY (ARRAY['requested'::text, 'purged'::text, 'cancelled'::text, 'expedited'::text]))),
    CONSTRAINT purge_audit_scope_ck CHECK ((scope = ANY (ARRAY['environment'::text, 'project'::text, 'organization'::text, 'end_user'::text])))
);

ALTER TABLE ONLY public.purge_audit FORCE ROW LEVEL SECURITY;

--
-- Name: session; Type: TABLE; Schema: public
--

CREATE TABLE public.session (
    id text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    token text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    ip_address text,
    user_agent text,
    user_id text NOT NULL,
    active_organization_id text
);

--
-- Name: span; Type: TABLE; Schema: public
--

CREATE TABLE public.span (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    trace_id text NOT NULL,
    span_id text NOT NULL,
    trace_ref text NOT NULL,
    span_ref text NOT NULL,
    parent_span_id text,
    name text NOT NULL,
    kind text NOT NULL,
    service_name text,
    scope_name text,
    scope_version text,
    started_at timestamp with time zone,
    ended_at timestamp with time zone,
    received_at timestamp with time zone NOT NULL,
    duration_ms double precision,
    status text NOT NULL,
    seq bigint NOT NULL,
    conversation_key text,
    conversation_title text,
    end_user_ref text,
    agent_key text,
    runtime text,
    llm_provider text,
    llm_model text,
    llm_tokens_in bigint,
    llm_tokens_out bigint,
    llm_tokens_cache_read bigint,
    llm_tokens_cache_write bigint,
    llm_tokens_reasoning bigint,
    tool_name text,
    tool_kind text,
    tool_side text,
    tool_call_id text,
    tool_remote boolean,
    tool_server text,
    tool_declared_op text,
    app_protocol text,
    app_operation text,
    app_host text,
    app_port integer,
    app_target text,
    app_target_template text,
    app_system text,
    app_status_code integer,
    app_access text,
    step_name text,
    step_attempt integer,
    step_derivation text,
    step_status text,
    pipeline_ref text,
    pipeline_name text,
    pipeline_parent_ref text,
    step_version_label text,
    step_version_hash text,
    obs_op text,
    obs_level text,
    obs_event_id text,
    obs_observed_at timestamp with time zone,
    obs_since timestamp with time zone,
    obs_poll_interval_s double precision,
    obs_config_version text,
    obs_resync boolean,
    obs_version text,
    obs_index_name text,
    obs_chunk_id text,
    obs_text_hash text,
    obs_source_name text,
    obs_source_id text,
    obs_source_version text,
    obs_source_hash text,
    obs_source_kind text,
    obs_etag text,
    obs_last_modified timestamp with time zone,
    obs_size bigint,
    obs_id_mode text,
    obs_chunker_version text,
    obs_embed_model text,
    obs_data_source text,
    agent_name text,
    turn_kind text,
    turn_status text,
    turn_confidence public.confidence,
    turn_adapter text,
    llm_operation text,
    llm_confidence public.confidence,
    transport_dialect text,
    tool_status text,
    tool_confidence public.confidence,
    tool_adapter text,
    tool_side_inferred boolean,
    pair_id text,
    app_scheme text,
    app_side text,
    app_template_derived boolean,
    app_server text,
    app_declared_op text,
    app_access_basis text,
    app_protocol_call boolean,
    app_graphql_type text,
    app_status text,
    app_adapter text,
    step_kind text,
    step_source_id text,
    step_id_mode text,
    step_chunker_version text,
    step_embed_model text,
    step_truncated boolean,
    step_ignored text[],
    obs_kind text,
    conversation_ref text
);

ALTER TABLE ONLY public.span FORCE ROW LEVEL SECURITY;

--
-- Name: span_artifact_pair; Type: TABLE; Schema: public
--

CREATE TABLE public.span_artifact_pair (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    input_position integer NOT NULL,
    output_position integer NOT NULL
);

ALTER TABLE ONLY public.span_artifact_pair FORCE ROW LEVEL SECURITY;

--
-- Name: span_artifact_pair_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_artifact_pair ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_artifact_pair_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_artifact_ref; Type: TABLE; Schema: public
--

CREATE TABLE public.span_artifact_ref (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    direction text NOT NULL,
    "position" integer NOT NULL,
    artifact_kind text NOT NULL,
    artifact_ref text NOT NULL,
    version_label text,
    version_hash text
);

ALTER TABLE ONLY public.span_artifact_ref FORCE ROW LEVEL SECURITY;

--
-- Name: span_artifact_ref_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_artifact_ref ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_artifact_ref_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_chunk; Type: TABLE; Schema: public
--

CREATE TABLE public.span_chunk (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    "position" integer NOT NULL,
    chunk_id text NOT NULL,
    text_hash text
);

ALTER TABLE ONLY public.span_chunk FORCE ROW LEVEL SECURITY;

--
-- Name: span_chunk_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_chunk ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_chunk_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_document; Type: TABLE; Schema: public
--

CREATE TABLE public.span_document (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    rank integer NOT NULL,
    item_ref text NOT NULL,
    score double precision,
    kind text NOT NULL,
    content_hash text,
    text_hash text,
    declared jsonb,
    verifiable boolean DEFAULT true NOT NULL,
    identified boolean DEFAULT true NOT NULL
);

ALTER TABLE ONLY public.span_document FORCE ROW LEVEL SECURITY;

--
-- Name: span_document_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_document ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_document_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_event; Type: TABLE; Schema: public
--

CREATE TABLE public.span_event (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    "position" integer NOT NULL,
    name text NOT NULL,
    "time" timestamp with time zone,
    exception_type text,
    exception_message text,
    attributes jsonb
);

ALTER TABLE ONLY public.span_event FORCE ROW LEVEL SECURITY;

--
-- Name: span_event_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_event ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_event_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_link; Type: TABLE; Schema: public
--

CREATE TABLE public.span_link (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    span_id bigint NOT NULL,
    "position" integer NOT NULL,
    linked_trace_id text NOT NULL,
    linked_span_id text NOT NULL,
    trace_state text,
    attributes jsonb
);

ALTER TABLE ONLY public.span_link FORCE ROW LEVEL SECURITY;

--
-- Name: span_link_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_link ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_link_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: span_rebuild_cursor; Type: TABLE; Schema: public
--

CREATE TABLE public.span_rebuild_cursor (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    last_seq bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    projection_tag text,
    rebuild_seq bigint
);

ALTER TABLE ONLY public.span_rebuild_cursor FORCE ROW LEVEL SECURITY;

--
-- Name: span_text; Type: TABLE; Schema: public
--

CREATE TABLE public.span_text (
    id bigint NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    seq bigint NOT NULL,
    trace_id text NOT NULL,
    span_id text NOT NULL,
    started_at timestamp with time zone,
    location text NOT NULL,
    "position" integer NOT NULL,
    key text NOT NULL,
    value text,
    bytes integer NOT NULL,
    truncated boolean DEFAULT false NOT NULL,
    omitted_keys text[],
    received_at timestamp with time zone DEFAULT now() NOT NULL,
    expired_at timestamp with time zone,
    CONSTRAINT span_text_bytes_ck CHECK (((bytes >= 0) AND ("position" >= 0))),
    CONSTRAINT span_text_location_ck CHECK ((location = ANY (ARRAY['span'::text, 'event'::text, 'link'::text, 'status'::text]))),
    CONSTRAINT span_text_state_ck CHECK (((value IS NOT NULL) OR (expired_at IS NOT NULL) OR truncated))
);

ALTER TABLE ONLY public.span_text FORCE ROW LEVEL SECURITY;

--
-- Name: span_text_id_seq; Type: SEQUENCE; Schema: public
--

ALTER TABLE public.span_text ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME public.span_text_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: usage_counter; Type: TABLE; Schema: public
--

CREATE TABLE public.usage_counter (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    month date NOT NULL,
    spans bigint DEFAULT 0 NOT NULL
);

ALTER TABLE ONLY public.usage_counter FORCE ROW LEVEL SECURITY;

--
-- Name: user; Type: TABLE; Schema: public
--

CREATE TABLE public."user" (
    id text NOT NULL,
    name text NOT NULL,
    email text NOT NULL,
    email_verified boolean DEFAULT false NOT NULL,
    image text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: verification; Type: TABLE; Schema: public
--

CREATE TABLE public.verification (
    id text NOT NULL,
    identifier text NOT NULL,
    value text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: instance_license instance_license_pkey; Type: CONSTRAINT; Schema: licensing
--

ALTER TABLE ONLY licensing.instance_license
    ADD CONSTRAINT instance_license_pkey PRIMARY KEY (singleton);

--
-- Name: instance instance_pkey; Type: CONSTRAINT; Schema: licensing
--

ALTER TABLE ONLY licensing.instance
    ADD CONSTRAINT instance_pkey PRIMARY KEY (singleton);

--
-- Name: license_iat_seen license_iat_seen_pkey; Type: CONSTRAINT; Schema: licensing
--

ALTER TABLE ONLY licensing.license_iat_seen
    ADD CONSTRAINT license_iat_seen_pkey PRIMARY KEY (license_id);

--
-- Name: org_license org_license_pkey; Type: CONSTRAINT; Schema: licensing
--

ALTER TABLE ONLY licensing.org_license
    ADD CONSTRAINT org_license_pkey PRIMARY KEY (org_id);

--
-- Name: account account_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.account
    ADD CONSTRAINT account_pkey PRIMARY KEY (id);

--
-- Name: api_key api_key_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.api_key
    ADD CONSTRAINT api_key_pkey PRIMARY KEY (id);

--
-- Name: apikey apikey_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.apikey
    ADD CONSTRAINT apikey_pkey PRIMARY KEY (id);

--
-- Name: end_user_erasure end_user_erasure_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_erasure
    ADD CONSTRAINT end_user_erasure_pkey PRIMARY KEY (id);

--
-- Name: end_user_erasure_trace end_user_erasure_trace_erasure_id_environment_id_trace_id_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_erasure_trace
    ADD CONSTRAINT end_user_erasure_trace_erasure_id_environment_id_trace_id_pk PRIMARY KEY (erasure_id, environment_id, trace_id);

--
-- Name: end_user_trace end_user_trace_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_trace
    ADD CONSTRAINT end_user_trace_pk PRIMARY KEY (tenant_id, project_id, user_ref, environment_id, trace_id);

--
-- Name: environment environment_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.environment
    ADD CONSTRAINT environment_pkey PRIMARY KEY (id);

--
-- Name: environment environment_tenant_project_id_uq; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.environment
    ADD CONSTRAINT environment_tenant_project_id_uq UNIQUE (tenant_id, project_id, id);

--
-- Name: evidence_chain_floor evidence_chain_floor_tenant_id_project_id_environment_id_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_chain_floor
    ADD CONSTRAINT evidence_chain_floor_tenant_id_project_id_environment_id_pk PRIMARY KEY (tenant_id, project_id, environment_id);

--
-- Name: evidence_chain_head evidence_chain_head_tenant_id_project_id_environment_id_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_chain_head
    ADD CONSTRAINT evidence_chain_head_tenant_id_project_id_environment_id_pk PRIMARY KEY (tenant_id, project_id, environment_id);

--
-- Name: evidence_event evidence_event_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_event
    ADD CONSTRAINT evidence_event_pkey PRIMARY KEY (id);

--
-- Name: invitation invitation_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.invitation
    ADD CONSTRAINT invitation_pkey PRIMARY KEY (id);

--
-- Name: jwks jwks_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.jwks
    ADD CONSTRAINT jwks_pkey PRIMARY KEY (id);

--
-- Name: limit_counter limit_counter_tenant_id_name_period_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.limit_counter
    ADD CONSTRAINT limit_counter_tenant_id_name_period_pk PRIMARY KEY (tenant_id, name, period);

--
-- Name: member member_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.member
    ADD CONSTRAINT member_pkey PRIMARY KEY (id);

--
-- Name: oauth_access_token oauth_access_token_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_pkey PRIMARY KEY (id);

--
-- Name: oauth_access_token oauth_access_token_token_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_token_unique UNIQUE (token);

--
-- Name: oauth_client_assertion oauth_client_assertion_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client_assertion
    ADD CONSTRAINT oauth_client_assertion_pkey PRIMARY KEY (id);

--
-- Name: oauth_client oauth_client_client_id_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client
    ADD CONSTRAINT oauth_client_client_id_unique UNIQUE (client_id);

--
-- Name: oauth_client oauth_client_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client
    ADD CONSTRAINT oauth_client_pkey PRIMARY KEY (id);

--
-- Name: oauth_client_resource oauth_client_resource_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client_resource
    ADD CONSTRAINT oauth_client_resource_pkey PRIMARY KEY (id);

--
-- Name: oauth_consent oauth_consent_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_consent
    ADD CONSTRAINT oauth_consent_pkey PRIMARY KEY (id);

--
-- Name: oauth_refresh_token oauth_refresh_token_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_pkey PRIMARY KEY (id);

--
-- Name: oauth_refresh_token oauth_refresh_token_token_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_token_unique UNIQUE (token);

--
-- Name: oauth_resource oauth_resource_identifier_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_resource
    ADD CONSTRAINT oauth_resource_identifier_unique UNIQUE (identifier);

--
-- Name: oauth_resource oauth_resource_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_resource
    ADD CONSTRAINT oauth_resource_pkey PRIMARY KEY (id);

--
-- Name: organization_deletion organization_deletion_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.organization_deletion
    ADD CONSTRAINT organization_deletion_pkey PRIMARY KEY (tenant_id);

--
-- Name: organization organization_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.organization
    ADD CONSTRAINT organization_pkey PRIMARY KEY (id);

--
-- Name: organization organization_slug_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.organization
    ADD CONSTRAINT organization_slug_unique UNIQUE (slug);

--
-- Name: project project_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.project
    ADD CONSTRAINT project_pkey PRIMARY KEY (id);

--
-- Name: project project_tenant_id_id_uq; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.project
    ADD CONSTRAINT project_tenant_id_id_uq UNIQUE (tenant_id, id);

--
-- Name: purge_audit purge_audit_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.purge_audit
    ADD CONSTRAINT purge_audit_pkey PRIMARY KEY (id);

--
-- Name: session session_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.session
    ADD CONSTRAINT session_pkey PRIMARY KEY (id);

--
-- Name: session session_token_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.session
    ADD CONSTRAINT session_token_unique UNIQUE (token);

--
-- Name: span_artifact_pair span_artifact_pair_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_pair
    ADD CONSTRAINT span_artifact_pair_pkey PRIMARY KEY (id);

--
-- Name: span_artifact_ref span_artifact_ref_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_ref
    ADD CONSTRAINT span_artifact_ref_pkey PRIMARY KEY (id);

--
-- Name: span_chunk span_chunk_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_chunk
    ADD CONSTRAINT span_chunk_pkey PRIMARY KEY (id);

--
-- Name: span_document span_document_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_document
    ADD CONSTRAINT span_document_pkey PRIMARY KEY (id);

--
-- Name: span_event span_event_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_event
    ADD CONSTRAINT span_event_pkey PRIMARY KEY (id);

--
-- Name: span_link span_link_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_link
    ADD CONSTRAINT span_link_pkey PRIMARY KEY (id);

--
-- Name: span span_projection_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span
    ADD CONSTRAINT span_projection_pkey PRIMARY KEY (id);

--
-- Name: span_rebuild_cursor span_rebuild_cursor_tenant_id_project_id_environment_id_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_rebuild_cursor
    ADD CONSTRAINT span_rebuild_cursor_tenant_id_project_id_environment_id_pk PRIMARY KEY (tenant_id, project_id, environment_id);

--
-- Name: span_text span_text_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_text
    ADD CONSTRAINT span_text_pkey PRIMARY KEY (id);

--
-- Name: usage_counter usage_counter_tenant_id_project_id_environment_id_month_pk; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.usage_counter
    ADD CONSTRAINT usage_counter_tenant_id_project_id_environment_id_month_pk PRIMARY KEY (tenant_id, project_id, environment_id, month);

--
-- Name: user user_email_unique; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public."user"
    ADD CONSTRAINT user_email_unique UNIQUE (email);

--
-- Name: user user_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public."user"
    ADD CONSTRAINT user_pkey PRIMARY KEY (id);

--
-- Name: verification verification_pkey; Type: CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.verification
    ADD CONSTRAINT verification_pkey PRIMARY KEY (id);

--
-- Name: account_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "account_userId_idx" ON public.account USING btree (user_id);

--
-- Name: api_key_environment_idx; Type: INDEX; Schema: public
--

CREATE INDEX api_key_environment_idx ON public.api_key USING btree (environment_id);

--
-- Name: api_key_hash_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX api_key_hash_uq ON public.api_key USING btree (hash);

--
-- Name: api_key_prefix_idx; Type: INDEX; Schema: public
--

CREATE INDEX api_key_prefix_idx ON public.api_key USING btree (prefix);

--
-- Name: apikey_key_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX apikey_key_uq ON public.apikey USING btree (key);

--
-- Name: apikey_referenceId_configId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "apikey_referenceId_configId_idx" ON public.apikey USING btree (reference_id, config_id);

--
-- Name: end_user_erasure_due_idx; Type: INDEX; Schema: public
--

CREATE INDEX end_user_erasure_due_idx ON public.end_user_erasure USING btree (requested_at) WHERE (status = 'pending'::text);

--
-- Name: end_user_erasure_pending_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX end_user_erasure_pending_uq ON public.end_user_erasure USING btree (tenant_id, project_id, user_ref) WHERE (status = 'pending'::text);

--
-- Name: end_user_erasure_trace_lookup_idx; Type: INDEX; Schema: public
--

CREATE INDEX end_user_erasure_trace_lookup_idx ON public.end_user_erasure_trace USING btree (tenant_id, project_id, environment_id, trace_id);

--
-- Name: end_user_trace_first_seq_idx; Type: INDEX; Schema: public
--

CREATE INDEX end_user_trace_first_seq_idx ON public.end_user_trace USING btree (tenant_id, project_id, environment_id, first_seq);

--
-- Name: end_user_trace_trace_idx; Type: INDEX; Schema: public
--

CREATE INDEX end_user_trace_trace_idx ON public.end_user_trace USING btree (tenant_id, project_id, environment_id, trace_id);

--
-- Name: environment_deleted_idx; Type: INDEX; Schema: public
--

CREATE INDEX environment_deleted_idx ON public.environment USING btree (deleted_at) WHERE (deleted_at IS NOT NULL);

--
-- Name: environment_project_slug_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX environment_project_slug_uq ON public.environment USING btree (project_id, slug);

--
-- Name: evidence_event_chain_seq_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX evidence_event_chain_seq_uq ON public.evidence_event USING btree (tenant_id, project_id, environment_id, seq);

--
-- Name: evidence_event_chain_trace_seq_idx; Type: INDEX; Schema: public
--

CREATE INDEX evidence_event_chain_trace_seq_idx ON public.evidence_event USING btree (tenant_id, project_id, environment_id, trace_id, seq);

--
-- Name: evidence_event_content_idx; Type: INDEX; Schema: public
--

CREATE INDEX evidence_event_content_idx ON public.evidence_event USING btree (tenant_id, project_id, environment_id, kind, content_hash, seq) WHERE (kind <> 'span'::text);

--
-- Name: evidence_event_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX evidence_event_received_idx ON public.evidence_event USING btree (tenant_id, project_id, environment_id, received_at, seq);

--
-- Name: evidence_event_trace_idx; Type: INDEX; Schema: public
--

CREATE INDEX evidence_event_trace_idx ON public.evidence_event USING btree (tenant_id, project_id, trace_id);

--
-- Name: invitation_email_idx; Type: INDEX; Schema: public
--

CREATE INDEX invitation_email_idx ON public.invitation USING btree (email);

--
-- Name: invitation_organizationId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "invitation_organizationId_idx" ON public.invitation USING btree (organization_id);

--
-- Name: member_organizationId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "member_organizationId_idx" ON public.member USING btree (organization_id);

--
-- Name: member_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "member_userId_idx" ON public.member USING btree (user_id);

--
-- Name: oauthAccessToken_authorizationCodeId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthAccessToken_authorizationCodeId_idx" ON public.oauth_access_token USING btree (authorization_code_id);

--
-- Name: oauthAccessToken_clientId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthAccessToken_clientId_idx" ON public.oauth_access_token USING btree (client_id);

--
-- Name: oauthAccessToken_refreshId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthAccessToken_refreshId_idx" ON public.oauth_access_token USING btree (refresh_id);

--
-- Name: oauthAccessToken_sessionId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthAccessToken_sessionId_idx" ON public.oauth_access_token USING btree (session_id);

--
-- Name: oauthAccessToken_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthAccessToken_userId_idx" ON public.oauth_access_token USING btree (user_id);

--
-- Name: oauthClientAssertion_expiresAt_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthClientAssertion_expiresAt_idx" ON public.oauth_client_assertion USING btree (expires_at);

--
-- Name: oauthClientResource_clientId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthClientResource_clientId_idx" ON public.oauth_client_resource USING btree (client_id);

--
-- Name: oauthClientResource_clientId_resourceId_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX "oauthClientResource_clientId_resourceId_uq" ON public.oauth_client_resource USING btree (client_id, resource_id);

--
-- Name: oauthClientResource_resourceId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthClientResource_resourceId_idx" ON public.oauth_client_resource USING btree (resource_id);

--
-- Name: oauthClient_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthClient_userId_idx" ON public.oauth_client USING btree (user_id);

--
-- Name: oauthConsent_clientId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthConsent_clientId_idx" ON public.oauth_consent USING btree (client_id);

--
-- Name: oauthConsent_userId_clientId_referenceId_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX "oauthConsent_userId_clientId_referenceId_uq" ON public.oauth_consent USING btree (user_id, client_id, reference_id);

--
-- Name: oauthConsent_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthConsent_userId_idx" ON public.oauth_consent USING btree (user_id);

--
-- Name: oauthRefreshToken_authorizationCodeId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthRefreshToken_authorizationCodeId_idx" ON public.oauth_refresh_token USING btree (authorization_code_id);

--
-- Name: oauthRefreshToken_clientId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthRefreshToken_clientId_idx" ON public.oauth_refresh_token USING btree (client_id);

--
-- Name: oauthRefreshToken_expiresAt_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthRefreshToken_expiresAt_idx" ON public.oauth_refresh_token USING btree (expires_at);

--
-- Name: oauthRefreshToken_sessionId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthRefreshToken_sessionId_idx" ON public.oauth_refresh_token USING btree (session_id);

--
-- Name: oauthRefreshToken_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "oauthRefreshToken_userId_idx" ON public.oauth_refresh_token USING btree (user_id);

--
-- Name: project_deleted_idx; Type: INDEX; Schema: public
--

CREATE INDEX project_deleted_idx ON public.project USING btree (deleted_at) WHERE (deleted_at IS NOT NULL);

--
-- Name: project_tenant_demo_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX project_tenant_demo_uq ON public.project USING btree (tenant_id) WHERE (kind = 'demo'::text);

--
-- Name: project_tenant_slug_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX project_tenant_slug_uq ON public.project USING btree (tenant_id, slug);

--
-- Name: purge_audit_tenant_idx; Type: INDEX; Schema: public
--

CREATE INDEX purge_audit_tenant_idx ON public.purge_audit USING btree (tenant_id, requested_at);

--
-- Name: session_userId_idx; Type: INDEX; Schema: public
--

CREATE INDEX "session_userId_idx" ON public.session USING btree (user_id);

--
-- Name: span_activity_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_activity_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at) INCLUDE (trace_id, span_id, parent_span_id, started_at, turn_kind, tool_kind, llm_operation) WHERE ((turn_kind = 'agent'::text) OR (llm_operation IS NOT NULL) OR (tool_name IS NOT NULL) OR (tool_kind IS NOT NULL));

--
-- Name: span_artifact_pair_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_artifact_pair_uq ON public.span_artifact_pair USING btree (span_id, input_position, output_position);

--
-- Name: span_artifact_ref_artifact_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_artifact_ref_artifact_idx ON public.span_artifact_ref USING btree (tenant_id, project_id, environment_id, artifact_kind, artifact_ref);

--
-- Name: span_artifact_ref_position_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_artifact_ref_position_uq ON public.span_artifact_ref USING btree (span_id, direction, "position");

--
-- Name: span_chunk_chunk_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_chunk_chunk_idx ON public.span_chunk USING btree (tenant_id, project_id, environment_id, chunk_id);

--
-- Name: span_chunk_position_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_chunk_position_uq ON public.span_chunk USING btree (span_id, "position");

--
-- Name: span_conversation_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_conversation_idx ON public.span USING btree (tenant_id, project_id, environment_id, conversation_key, started_at) INCLUDE (trace_id, ended_at) WHERE (conversation_key IS NOT NULL);

--
-- Name: span_conversation_ref_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_conversation_ref_idx ON public.span USING btree (tenant_id, project_id, environment_id, conversation_ref) WHERE (conversation_ref IS NOT NULL);

--
-- Name: span_document_item_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_document_item_idx ON public.span_document USING btree (tenant_id, project_id, environment_id, item_ref);

--
-- Name: span_document_rank_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_document_rank_uq ON public.span_document USING btree (span_id, rank);

--
-- Name: span_end_user_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_end_user_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, end_user_ref, received_at) WHERE (end_user_ref IS NOT NULL);

--
-- Name: span_event_position_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_event_position_uq ON public.span_event USING btree (span_id, "position");

--
-- Name: span_identity_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_identity_idx ON public.span USING btree (tenant_id, project_id, environment_id, trace_id, span_id, seq DESC NULLS LAST);

--
-- Name: span_link_linked_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_link_linked_idx ON public.span_link USING btree (tenant_id, project_id, environment_id, linked_trace_id);

--
-- Name: span_link_position_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_link_position_uq ON public.span_link USING btree (span_id, "position");

--
-- Name: span_operation_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_operation_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at) INCLUDE (id, trace_id, span_id, seq, app_protocol) WHERE ((app_protocol IS NOT NULL) OR (obs_kind = 'record_write'::text));

--
-- Name: span_pipeline_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_pipeline_idx ON public.span USING btree (tenant_id, project_id, environment_id, pipeline_ref, started_at) INCLUDE (trace_id, span_id, seq, step_name, status, ended_at) WHERE (pipeline_ref IS NOT NULL);

--
-- Name: span_pipeline_parent_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_pipeline_parent_idx ON public.span USING btree (tenant_id, project_id, environment_id, pipeline_parent_ref) WHERE (pipeline_parent_ref IS NOT NULL);

--
-- Name: span_pipeline_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_pipeline_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at) INCLUDE (pipeline_ref, started_at) WHERE (pipeline_ref IS NOT NULL);

--
-- Name: span_received_desc_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_received_desc_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at DESC NULLS LAST, span_ref);

--
-- Name: span_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at, id);

--
-- Name: span_seq_uq; Type: INDEX; Schema: public
--

CREATE UNIQUE INDEX span_seq_uq ON public.span USING btree (tenant_id, project_id, environment_id, seq);

--
-- Name: span_service_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_service_idx ON public.span USING btree (tenant_id, project_id, environment_id, service_name, received_at);

--
-- Name: span_status_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_status_idx ON public.span USING btree (tenant_id, project_id, environment_id, status, received_at);

--
-- Name: span_step_kind_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_step_kind_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, step_kind, received_at) WHERE (step_kind IS NOT NULL);

--
-- Name: span_text_export_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_text_export_idx ON public.span_text USING btree (tenant_id, project_id, environment_id, id);

--
-- Name: span_text_live_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_text_live_idx ON public.span_text USING btree (tenant_id, project_id, received_at) WHERE (value IS NOT NULL);

--
-- Name: span_text_span_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_text_span_idx ON public.span_text USING btree (tenant_id, project_id, environment_id, trace_id, span_id);

--
-- Name: span_tool_received_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_tool_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at) INCLUDE (tool_name, trace_id) WHERE (tool_kind IS NOT NULL);

--
-- Name: span_trace_ref_idx; Type: INDEX; Schema: public
--

CREATE INDEX span_trace_ref_idx ON public.span USING btree (tenant_id, project_id, environment_id, trace_ref);

--
-- Name: verification_expiresAt_idx; Type: INDEX; Schema: public
--

CREATE INDEX "verification_expiresAt_idx" ON public.verification USING btree (expires_at);

--
-- Name: verification_identifier_idx; Type: INDEX; Schema: public
--

CREATE INDEX verification_identifier_idx ON public.verification USING btree (identifier);

--
-- Name: end_user_trace end_user_trace_follow; Type: TRIGGER; Schema: public
--

CREATE TRIGGER end_user_trace_follow AFTER INSERT ON public.end_user_trace REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION public.ctxflow_end_user_trace_follow();

--
-- Name: evidence_chain_head evidence_chain_head_guard; Type: TRIGGER; Schema: public
--

CREATE TRIGGER evidence_chain_head_guard BEFORE INSERT OR UPDATE ON public.evidence_chain_head FOR EACH ROW EXECUTE FUNCTION public.evidence_chain_head_guard();

--
-- Name: evidence_event evidence_event_guard; Type: TRIGGER; Schema: public
--

CREATE TRIGGER evidence_event_guard BEFORE UPDATE ON public.evidence_event FOR EACH ROW EXECUTE FUNCTION public.ctxflow_evidence_event_guard();

--
-- Name: member member_keep_owner; Type: TRIGGER; Schema: public
--

CREATE TRIGGER member_keep_owner AFTER DELETE OR UPDATE OF role ON public.member FOR EACH ROW EXECUTE FUNCTION public.ctxflow_member_keep_owner();

--
-- Name: org_license org_license_org_id_organization_id_fk; Type: FK CONSTRAINT; Schema: licensing
--

ALTER TABLE ONLY licensing.org_license
    ADD CONSTRAINT org_license_org_id_organization_id_fk FOREIGN KEY (org_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: account account_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.account
    ADD CONSTRAINT account_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: api_key api_key_created_by_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.api_key
    ADD CONSTRAINT api_key_created_by_user_id_fk FOREIGN KEY (created_by) REFERENCES public."user"(id) ON DELETE SET NULL;

--
-- Name: api_key api_key_replaced_by_id_api_key_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.api_key
    ADD CONSTRAINT api_key_replaced_by_id_api_key_id_fk FOREIGN KEY (replaced_by_id) REFERENCES public.api_key(id) ON DELETE SET NULL;

--
-- Name: api_key api_key_tenant_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.api_key
    ADD CONSTRAINT api_key_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: api_key api_key_tenant_project_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.api_key
    ADD CONSTRAINT api_key_tenant_project_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: end_user_erasure end_user_erasure_project_id_project_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_erasure
    ADD CONSTRAINT end_user_erasure_project_id_project_id_fk FOREIGN KEY (project_id) REFERENCES public.project(id) ON DELETE CASCADE;

--
-- Name: end_user_erasure_trace end_user_erasure_trace_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_erasure_trace
    ADD CONSTRAINT end_user_erasure_trace_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: end_user_erasure_trace end_user_erasure_trace_erasure_id_end_user_erasure_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_erasure_trace
    ADD CONSTRAINT end_user_erasure_trace_erasure_id_end_user_erasure_id_fk FOREIGN KEY (erasure_id) REFERENCES public.end_user_erasure(id) ON DELETE CASCADE;

--
-- Name: end_user_trace end_user_trace_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.end_user_trace
    ADD CONSTRAINT end_user_trace_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: environment environment_tenant_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.environment
    ADD CONSTRAINT environment_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: environment environment_tenant_project_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.environment
    ADD CONSTRAINT environment_tenant_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE;

--
-- Name: evidence_chain_floor evidence_chain_floor_tenant_project_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_chain_floor
    ADD CONSTRAINT evidence_chain_floor_tenant_project_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: evidence_chain_head evidence_chain_head_tenant_project_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_chain_head
    ADD CONSTRAINT evidence_chain_head_tenant_project_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id);

--
-- Name: evidence_event evidence_event_tenant_project_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.evidence_event
    ADD CONSTRAINT evidence_event_tenant_project_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id);

--
-- Name: invitation invitation_inviter_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.invitation
    ADD CONSTRAINT invitation_inviter_id_user_id_fk FOREIGN KEY (inviter_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: invitation invitation_organization_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.invitation
    ADD CONSTRAINT invitation_organization_id_organization_id_fk FOREIGN KEY (organization_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: limit_counter limit_counter_tenant_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.limit_counter
    ADD CONSTRAINT limit_counter_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: member member_organization_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.member
    ADD CONSTRAINT member_organization_id_organization_id_fk FOREIGN KEY (organization_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: member member_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.member
    ADD CONSTRAINT member_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: oauth_access_token oauth_access_token_client_id_oauth_client_client_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_client_id_oauth_client_client_id_fk FOREIGN KEY (client_id) REFERENCES public.oauth_client(client_id) ON DELETE CASCADE;

--
-- Name: oauth_access_token oauth_access_token_refresh_id_oauth_refresh_token_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_refresh_id_oauth_refresh_token_id_fk FOREIGN KEY (refresh_id) REFERENCES public.oauth_refresh_token(id) ON DELETE CASCADE;

--
-- Name: oauth_access_token oauth_access_token_session_id_session_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_session_id_session_id_fk FOREIGN KEY (session_id) REFERENCES public.session(id) ON DELETE SET NULL;

--
-- Name: oauth_access_token oauth_access_token_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_access_token
    ADD CONSTRAINT oauth_access_token_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: oauth_client_resource oauth_client_resource_client_id_oauth_client_client_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client_resource
    ADD CONSTRAINT oauth_client_resource_client_id_oauth_client_client_id_fk FOREIGN KEY (client_id) REFERENCES public.oauth_client(client_id) ON DELETE CASCADE;

--
-- Name: oauth_client_resource oauth_client_resource_resource_id_oauth_resource_identifier_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client_resource
    ADD CONSTRAINT oauth_client_resource_resource_id_oauth_resource_identifier_fk FOREIGN KEY (resource_id) REFERENCES public.oauth_resource(identifier) ON DELETE CASCADE;

--
-- Name: oauth_client oauth_client_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_client
    ADD CONSTRAINT oauth_client_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: oauth_consent oauth_consent_client_id_oauth_client_client_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_consent
    ADD CONSTRAINT oauth_consent_client_id_oauth_client_client_id_fk FOREIGN KEY (client_id) REFERENCES public.oauth_client(client_id) ON DELETE CASCADE;

--
-- Name: oauth_consent oauth_consent_reference_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_consent
    ADD CONSTRAINT oauth_consent_reference_id_organization_id_fk FOREIGN KEY (reference_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: oauth_consent oauth_consent_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_consent
    ADD CONSTRAINT oauth_consent_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: oauth_refresh_token oauth_refresh_token_client_id_oauth_client_client_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_client_id_oauth_client_client_id_fk FOREIGN KEY (client_id) REFERENCES public.oauth_client(client_id) ON DELETE CASCADE;

--
-- Name: oauth_refresh_token oauth_refresh_token_reference_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_reference_id_organization_id_fk FOREIGN KEY (reference_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: oauth_refresh_token oauth_refresh_token_session_id_session_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_session_id_session_id_fk FOREIGN KEY (session_id) REFERENCES public.session(id) ON DELETE SET NULL;

--
-- Name: oauth_refresh_token oauth_refresh_token_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.oauth_refresh_token
    ADD CONSTRAINT oauth_refresh_token_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: organization_deletion organization_deletion_tenant_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.organization_deletion
    ADD CONSTRAINT organization_deletion_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: project project_tenant_id_organization_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.project
    ADD CONSTRAINT project_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;

--
-- Name: session session_user_id_user_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.session
    ADD CONSTRAINT session_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE;

--
-- Name: span_artifact_pair span_artifact_pair_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_pair
    ADD CONSTRAINT span_artifact_pair_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_artifact_pair span_artifact_pair_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_pair
    ADD CONSTRAINT span_artifact_pair_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span_artifact_ref span_artifact_ref_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_ref
    ADD CONSTRAINT span_artifact_ref_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_artifact_ref span_artifact_ref_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_artifact_ref
    ADD CONSTRAINT span_artifact_ref_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span_chunk span_chunk_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_chunk
    ADD CONSTRAINT span_chunk_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_chunk span_chunk_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_chunk
    ADD CONSTRAINT span_chunk_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span_document span_document_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_document
    ADD CONSTRAINT span_document_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_document span_document_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_document
    ADD CONSTRAINT span_document_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span span_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span
    ADD CONSTRAINT span_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_event span_event_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_event
    ADD CONSTRAINT span_event_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_event span_event_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_event
    ADD CONSTRAINT span_event_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span_link span_link_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_link
    ADD CONSTRAINT span_link_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_link span_link_span_id_span_id_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_link
    ADD CONSTRAINT span_link_span_id_span_id_fk FOREIGN KEY (span_id) REFERENCES public.span(id) ON DELETE CASCADE;

--
-- Name: span_rebuild_cursor span_rebuild_cursor_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_rebuild_cursor
    ADD CONSTRAINT span_rebuild_cursor_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: span_text span_text_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.span_text
    ADD CONSTRAINT span_text_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: usage_counter usage_counter_environment_fk; Type: FK CONSTRAINT; Schema: public
--

ALTER TABLE ONLY public.usage_counter
    ADD CONSTRAINT usage_counter_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE;

--
-- Name: org_license; Type: ROW SECURITY; Schema: licensing
--

ALTER TABLE licensing.org_license ENABLE ROW LEVEL SECURITY;

--
-- Name: org_license tenant_isolation; Type: POLICY; Schema: licensing
--

CREATE POLICY tenant_isolation ON licensing.org_license USING ((org_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text))) WITH CHECK ((org_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

--
-- Name: api_key; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.api_key ENABLE ROW LEVEL SECURITY;

--
-- Name: end_user_erasure; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.end_user_erasure ENABLE ROW LEVEL SECURITY;

--
-- Name: end_user_erasure_trace; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.end_user_erasure_trace ENABLE ROW LEVEL SECURITY;

--
-- Name: end_user_trace; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.end_user_trace ENABLE ROW LEVEL SECURITY;

--
-- Name: end_user_trace end_user_trace_insert; Type: POLICY; Schema: public
--

CREATE POLICY end_user_trace_insert ON public.end_user_trace FOR INSERT WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: end_user_trace end_user_trace_select; Type: POLICY; Schema: public
--

CREATE POLICY end_user_trace_select ON public.end_user_trace FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: environment; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.environment ENABLE ROW LEVEL SECURITY;

--
-- Name: end_user_erasure erasure_select; Type: POLICY; Schema: public
--

CREATE POLICY erasure_select ON public.end_user_erasure FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: end_user_erasure_trace erasure_trace_select; Type: POLICY; Schema: public
--

CREATE POLICY erasure_trace_select ON public.end_user_erasure_trace FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_chain_floor; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.evidence_chain_floor ENABLE ROW LEVEL SECURITY;

--
-- Name: evidence_chain_head; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.evidence_chain_head ENABLE ROW LEVEL SECURITY;

--
-- Name: evidence_event; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.evidence_event ENABLE ROW LEVEL SECURITY;

--
-- Name: evidence_chain_floor floor_select; Type: POLICY; Schema: public
--

CREATE POLICY floor_select ON public.evidence_chain_floor FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_chain_head head_insert; Type: POLICY; Schema: public
--

CREATE POLICY head_insert ON public.evidence_chain_head FOR INSERT WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_chain_head head_select; Type: POLICY; Schema: public
--

CREATE POLICY head_select ON public.evidence_chain_head FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_chain_head head_update; Type: POLICY; Schema: public
--

CREATE POLICY head_update ON public.evidence_chain_head FOR UPDATE USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_event ledger_insert; Type: POLICY; Schema: public
--

CREATE POLICY ledger_insert ON public.evidence_event FOR INSERT WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: evidence_event ledger_select; Type: POLICY; Schema: public
--

CREATE POLICY ledger_select ON public.evidence_event FOR SELECT USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: limit_counter; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.limit_counter ENABLE ROW LEVEL SECURITY;

--
-- Name: organization_deletion org_deletion_select; Type: POLICY; Schema: public
--

CREATE POLICY org_deletion_select ON public.organization_deletion FOR SELECT USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

--
-- Name: organization_deletion; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.organization_deletion ENABLE ROW LEVEL SECURITY;

--
-- Name: project; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.project ENABLE ROW LEVEL SECURITY;

--
-- Name: purge_audit; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.purge_audit ENABLE ROW LEVEL SECURITY;

--
-- Name: purge_audit purge_audit_select; Type: POLICY; Schema: public
--

CREATE POLICY purge_audit_select ON public.purge_audit FOR SELECT USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

--
-- Name: span; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span ENABLE ROW LEVEL SECURITY;

--
-- Name: span_artifact_pair; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_artifact_pair ENABLE ROW LEVEL SECURITY;

--
-- Name: span_artifact_ref; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_artifact_ref ENABLE ROW LEVEL SECURITY;

--
-- Name: span_chunk; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_chunk ENABLE ROW LEVEL SECURITY;

--
-- Name: span_document; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_document ENABLE ROW LEVEL SECURITY;

--
-- Name: span_event; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_event ENABLE ROW LEVEL SECURITY;

--
-- Name: span_link; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_link ENABLE ROW LEVEL SECURITY;

--
-- Name: span_rebuild_cursor; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_rebuild_cursor ENABLE ROW LEVEL SECURITY;

--
-- Name: span_text; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.span_text ENABLE ROW LEVEL SECURITY;

--
-- Name: api_key tenant_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_isolation ON public.api_key USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))));

--
-- Name: environment tenant_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_isolation ON public.environment USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))) AND (deleted_at IS NULL))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))) AND (deleted_at IS NULL)));

--
-- Name: limit_counter tenant_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_isolation ON public.limit_counter USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text))) WITH CHECK ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

--
-- Name: project tenant_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_isolation ON public.project USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (id = NULLIF(current_setting('app.project_id'::text, true), ''::text))) AND (deleted_at IS NULL))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND ((NULLIF(current_setting('app.project_id'::text, true), ''::text) IS NULL) OR (id = NULLIF(current_setting('app.project_id'::text, true), ''::text))) AND (deleted_at IS NULL)));

--
-- Name: usage_counter tenant_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_isolation ON public.usage_counter USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text))) WITH CHECK ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

--
-- Name: span tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_artifact_pair tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_artifact_pair USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_artifact_ref tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_artifact_ref USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_chunk tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_chunk USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_document tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_document USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_event tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_event USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_link tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_link USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_rebuild_cursor tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_rebuild_cursor USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: span_text tenant_project_isolation; Type: POLICY; Schema: public
--

CREATE POLICY tenant_project_isolation ON public.span_text USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

--
-- Name: usage_counter; Type: ROW SECURITY; Schema: public
--

ALTER TABLE public.usage_counter ENABLE ROW LEVEL SECURITY;

--
-- Name: SCHEMA licensing; Type: ACL; Schema: -
--

GRANT USAGE ON SCHEMA licensing TO ctxflow_app;

--
-- Name: SCHEMA public; Type: ACL; Schema: -; Owner: pg_database_owner
--

GRANT USAGE ON SCHEMA public TO ctxflow_app;

--
-- Name: FUNCTION ctxflow_cancel_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_cancel_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_cancel_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_cancelled_by text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_deletion_expedited(p_scope text, p_tenant text, p_project text, p_environment text, p_since timestamp with time zone); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_deletion_expedited(p_scope text, p_tenant text, p_project text, p_environment text, p_since timestamp with time zone) FROM PUBLIC;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_deletion_purged(p_tenant text, p_project text, p_since timestamp with time zone); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_deletion_purged(p_tenant text, p_project text, p_since timestamp with time zone) FROM PUBLIC;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_end_user_trace_follow(); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_end_user_trace_follow() FROM PUBLIC;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text); Type: ACL; Schema: public
--

REVOKE ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text) TO ctxflow_app;
GRANT ALL ON FUNCTION public.ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text) TO ctxflow_purger;

--
-- Name: FUNCTION ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_erasure_due(p_limit integer); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_due(p_limit integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_due(p_limit integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_erasure_finish(p_id text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_finish(p_id text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_finish(p_id text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_erasure_step(p_id text, p_batch integer); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_erasure_step(p_id text, p_batch integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_evidence_event_guard(); Type: ACL; Schema: public
--

REVOKE ALL ON FUNCTION public.ctxflow_evidence_event_guard() FROM PUBLIC;

--
-- Name: FUNCTION ctxflow_expedite_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_expedite_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_expedite_deletion(p_scope text, p_tenant text, p_project text, p_environment text, p_expedited_by text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_last_ingest(); Type: ACL; Schema: public; Owner: ctxflow_chain_scanner
--

SET LOCAL ROLE ctxflow_chain_scanner;
REVOKE ALL ON FUNCTION public.ctxflow_last_ingest() FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_last_ingest() TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_ledger_trim(p_tenant text, p_project text, p_env text, p_upto bigint, p_limit integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_mark_deleted(p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_mark_deleted(p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_mark_deleted(p_scope text, p_tenant text, p_project text, p_environment text, p_requested_by text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_organization_deleted(p_tenant text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_organization_deleted(p_tenant text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_organization_deleted(p_tenant text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_pending_deletions(p_scope text, p_tenant text, p_project text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_pending_impact(p_scope text, p_tenant text, p_project text, p_environment text, p_user text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_pending_impact(p_scope text, p_tenant text, p_project text, p_environment text, p_user text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_pending_impact(p_scope text, p_tenant text, p_project text, p_environment text, p_user text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_pending_organizations(p_user text); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_pending_organizations(p_user text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_pending_organizations(p_user text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_purge_due(p_limit integer); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_purge_due(p_limit integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_purge_due(p_limit integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer); Type: ACL; Schema: public; Owner: ctxflow_purger
--

SET LOCAL ROLE ctxflow_purger;
REVOKE ALL ON FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_purge_step(p_scope text, p_tenant text, p_project text, p_environment text, p_batch integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_record_api_key_rejection(p_hash text, p_prefix text); Type: ACL; Schema: public; Owner: ctxflow_key_resolver
--

SET LOCAL ROLE ctxflow_key_resolver;
REVOKE ALL ON FUNCTION public.ctxflow_record_api_key_rejection(p_hash text, p_prefix text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_record_api_key_rejection(p_hash text, p_prefix text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_resolve_api_key(p_hash text); Type: ACL; Schema: public; Owner: ctxflow_key_resolver
--

SET LOCAL ROLE ctxflow_key_resolver;
REVOKE ALL ON FUNCTION public.ctxflow_resolve_api_key(p_hash text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_resolve_api_key(p_hash text) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer); Type: ACL; Schema: public; Owner: ctxflow_chain_scanner
--

SET LOCAL ROLE ctxflow_chain_scanner;
REVOKE ALL ON FUNCTION public.ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_span_rebuild_chains(p_tag text, p_all boolean, p_project text, p_environment text, p_limit integer) TO ctxflow_app;

RESET ROLE;

--
-- Name: FUNCTION ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text); Type: ACL; Schema: public
--

REVOKE ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text) TO ctxflow_app;
GRANT ALL ON FUNCTION public.ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text) TO ctxflow_purger;

--
-- Name: TABLE instance; Type: ACL; Schema: licensing
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE licensing.instance TO ctxflow_app;

--
-- Name: TABLE instance_license; Type: ACL; Schema: licensing
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE licensing.instance_license TO ctxflow_app;

--
-- Name: TABLE license_iat_seen; Type: ACL; Schema: licensing
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE licensing.license_iat_seen TO ctxflow_app;

--
-- Name: TABLE org_license; Type: ACL; Schema: licensing
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE licensing.org_license TO ctxflow_app;

--
-- Name: TABLE account; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.account TO ctxflow_app;

--
-- Name: TABLE api_key; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.api_key TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.api_key TO ctxflow_purger;

--
-- Name: COLUMN api_key.id; Type: ACL; Schema: public
--

GRANT SELECT(id) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.tenant_id; Type: ACL; Schema: public
--

GRANT SELECT(tenant_id) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.project_id; Type: ACL; Schema: public
--

GRANT SELECT(project_id) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.environment_id; Type: ACL; Schema: public
--

GRANT SELECT(environment_id) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.prefix; Type: ACL; Schema: public
--

GRANT SELECT(prefix) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.hash; Type: ACL; Schema: public
--

GRANT SELECT(hash) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.revoked_at; Type: ACL; Schema: public
--

GRANT SELECT(revoked_at) ON TABLE public.api_key TO ctxflow_key_resolver;
GRANT UPDATE(revoked_at) ON TABLE public.api_key TO ctxflow_purger;

--
-- Name: COLUMN api_key.last_rejected_at; Type: ACL; Schema: public
--

GRANT SELECT(last_rejected_at),UPDATE(last_rejected_at) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: COLUMN api_key.last_rejection_reason; Type: ACL; Schema: public
--

GRANT UPDATE(last_rejection_reason) ON TABLE public.api_key TO ctxflow_key_resolver;

--
-- Name: TABLE apikey; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.apikey TO ctxflow_app;

--
-- Name: TABLE end_user_erasure; Type: ACL; Schema: public
--

GRANT SELECT ON TABLE public.end_user_erasure TO ctxflow_app;
GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.end_user_erasure TO ctxflow_purger;

--
-- Name: TABLE end_user_erasure_trace; Type: ACL; Schema: public
--

GRANT SELECT ON TABLE public.end_user_erasure_trace TO ctxflow_app;
GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.end_user_erasure_trace TO ctxflow_purger;

--
-- Name: TABLE end_user_trace; Type: ACL; Schema: public
--

GRANT SELECT,INSERT ON TABLE public.end_user_trace TO ctxflow_app;
GRANT SELECT,INSERT,DELETE ON TABLE public.end_user_trace TO ctxflow_purger;

--
-- Name: TABLE environment; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.environment TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.environment TO ctxflow_purger;

--
-- Name: COLUMN environment.id; Type: ACL; Schema: public
--

GRANT SELECT(id) ON TABLE public.environment TO ctxflow_key_resolver;
GRANT SELECT(id) ON TABLE public.environment TO ctxflow_chain_scanner;
GRANT SELECT(id) ON TABLE public.environment TO ctxflow_purger;

--
-- Name: COLUMN environment.tenant_id; Type: ACL; Schema: public
--

GRANT SELECT(tenant_id) ON TABLE public.environment TO ctxflow_key_resolver;
GRANT SELECT(tenant_id) ON TABLE public.environment TO ctxflow_chain_scanner;
GRANT SELECT(tenant_id) ON TABLE public.environment TO ctxflow_purger;

--
-- Name: COLUMN environment.project_id; Type: ACL; Schema: public
--

GRANT SELECT(project_id) ON TABLE public.environment TO ctxflow_key_resolver;
GRANT SELECT(project_id) ON TABLE public.environment TO ctxflow_chain_scanner;
GRANT SELECT(project_id) ON TABLE public.environment TO ctxflow_purger;

--
-- Name: COLUMN environment.deleted_at; Type: ACL; Schema: public
--

GRANT UPDATE(deleted_at) ON TABLE public.environment TO ctxflow_purger;
GRANT SELECT(deleted_at) ON TABLE public.environment TO ctxflow_key_resolver;
GRANT SELECT(deleted_at) ON TABLE public.environment TO ctxflow_chain_scanner;

--
-- Name: COLUMN environment.ledger_retention_days; Type: ACL; Schema: public
--

GRANT SELECT(ledger_retention_days) ON TABLE public.environment TO ctxflow_purger;

--
-- Name: TABLE evidence_chain_floor; Type: ACL; Schema: public
--

GRANT SELECT ON TABLE public.evidence_chain_floor TO ctxflow_app;
GRANT SELECT,INSERT,UPDATE ON TABLE public.evidence_chain_floor TO ctxflow_purger;

--
-- Name: TABLE evidence_chain_head; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,UPDATE ON TABLE public.evidence_chain_head TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.evidence_chain_head TO ctxflow_purger;

--
-- Name: COLUMN evidence_chain_head.tenant_id; Type: ACL; Schema: public
--

GRANT SELECT(tenant_id) ON TABLE public.evidence_chain_head TO ctxflow_chain_scanner;

--
-- Name: COLUMN evidence_chain_head.project_id; Type: ACL; Schema: public
--

GRANT SELECT(project_id) ON TABLE public.evidence_chain_head TO ctxflow_chain_scanner;

--
-- Name: COLUMN evidence_chain_head.environment_id; Type: ACL; Schema: public
--

GRANT SELECT(environment_id) ON TABLE public.evidence_chain_head TO ctxflow_chain_scanner;

--
-- Name: COLUMN evidence_chain_head.seq; Type: ACL; Schema: public
--

GRANT SELECT(seq) ON TABLE public.evidence_chain_head TO ctxflow_chain_scanner;
GRANT UPDATE(seq) ON TABLE public.evidence_chain_head TO ctxflow_purger;

--
-- Name: TABLE evidence_event; Type: ACL; Schema: public
--

GRANT SELECT,INSERT ON TABLE public.evidence_event TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: COLUMN evidence_event.id; Type: ACL; Schema: public
--

GRANT SELECT(id) ON TABLE public.evidence_event TO ctxflow_chain_scanner;

--
-- Name: COLUMN evidence_event.received_at; Type: ACL; Schema: public
--

GRANT SELECT(received_at) ON TABLE public.evidence_event TO ctxflow_chain_scanner;

--
-- Name: COLUMN evidence_event.event_time; Type: ACL; Schema: public
--

GRANT UPDATE(event_time) ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: COLUMN evidence_event.trace_id; Type: ACL; Schema: public
--

GRANT UPDATE(trace_id) ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: COLUMN evidence_event.span_id; Type: ACL; Schema: public
--

GRANT UPDATE(span_id) ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: COLUMN evidence_event.payload; Type: ACL; Schema: public
--

GRANT UPDATE(payload) ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: COLUMN evidence_event.redacted_at; Type: ACL; Schema: public
--

GRANT UPDATE(redacted_at) ON TABLE public.evidence_event TO ctxflow_purger;

--
-- Name: SEQUENCE evidence_event_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.evidence_event_id_seq TO ctxflow_app;

--
-- Name: TABLE invitation; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.invitation TO ctxflow_app;

--
-- Name: TABLE jwks; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.jwks TO ctxflow_app;

--
-- Name: TABLE limit_counter; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,UPDATE ON TABLE public.limit_counter TO ctxflow_app;

--
-- Name: TABLE member; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.member TO ctxflow_app;

--
-- Name: COLUMN member.organization_id; Type: ACL; Schema: public
--

GRANT SELECT(organization_id) ON TABLE public.member TO ctxflow_purger;

--
-- Name: COLUMN member.user_id; Type: ACL; Schema: public
--

GRANT SELECT(user_id) ON TABLE public.member TO ctxflow_purger;

--
-- Name: COLUMN member.role; Type: ACL; Schema: public
--

GRANT SELECT(role) ON TABLE public.member TO ctxflow_purger;

--
-- Name: TABLE oauth_access_token; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_access_token TO ctxflow_app;

--
-- Name: TABLE oauth_client; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_client TO ctxflow_app;

--
-- Name: TABLE oauth_client_assertion; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_client_assertion TO ctxflow_app;

--
-- Name: TABLE oauth_client_resource; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_client_resource TO ctxflow_app;

--
-- Name: TABLE oauth_consent; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_consent TO ctxflow_app;

--
-- Name: TABLE oauth_refresh_token; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_refresh_token TO ctxflow_app;

--
-- Name: TABLE oauth_resource; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.oauth_resource TO ctxflow_app;

--
-- Name: TABLE organization; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.organization TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.organization TO ctxflow_purger;

--
-- Name: COLUMN organization.id; Type: ACL; Schema: public
--

GRANT UPDATE(id) ON TABLE public.organization TO ctxflow_purger;

--
-- Name: TABLE organization_deletion; Type: ACL; Schema: public
--

GRANT SELECT ON TABLE public.organization_deletion TO ctxflow_app;
GRANT SELECT,INSERT,DELETE ON TABLE public.organization_deletion TO ctxflow_purger;

--
-- Name: TABLE project; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.project TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.project TO ctxflow_purger;

--
-- Name: COLUMN project.deleted_at; Type: ACL; Schema: public
--

GRANT UPDATE(deleted_at) ON TABLE public.project TO ctxflow_purger;

--
-- Name: TABLE purge_audit; Type: ACL; Schema: public
--

GRANT SELECT ON TABLE public.purge_audit TO ctxflow_app;
GRANT SELECT,INSERT ON TABLE public.purge_audit TO ctxflow_purger;

--
-- Name: TABLE session; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.session TO ctxflow_app;

--
-- Name: TABLE span; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span TO ctxflow_purger;

--
-- Name: TABLE span_artifact_pair; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_artifact_pair TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_artifact_pair TO ctxflow_purger;

--
-- Name: SEQUENCE span_artifact_pair_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_artifact_pair_id_seq TO ctxflow_app;

--
-- Name: TABLE span_artifact_ref; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_artifact_ref TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_artifact_ref TO ctxflow_purger;

--
-- Name: SEQUENCE span_artifact_ref_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_artifact_ref_id_seq TO ctxflow_app;

--
-- Name: TABLE span_chunk; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_chunk TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_chunk TO ctxflow_purger;

--
-- Name: SEQUENCE span_chunk_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_chunk_id_seq TO ctxflow_app;

--
-- Name: TABLE span_document; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_document TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_document TO ctxflow_purger;

--
-- Name: SEQUENCE span_document_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_document_id_seq TO ctxflow_app;

--
-- Name: TABLE span_event; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_event TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_event TO ctxflow_purger;

--
-- Name: SEQUENCE span_event_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_event_id_seq TO ctxflow_app;

--
-- Name: SEQUENCE span_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_id_seq TO ctxflow_app;

--
-- Name: TABLE span_link; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_link TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_link TO ctxflow_purger;

--
-- Name: SEQUENCE span_link_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_link_id_seq TO ctxflow_app;

--
-- Name: TABLE span_rebuild_cursor; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_rebuild_cursor TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_rebuild_cursor TO ctxflow_purger;

--
-- Name: COLUMN span_rebuild_cursor.tenant_id; Type: ACL; Schema: public
--

GRANT SELECT(tenant_id) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: COLUMN span_rebuild_cursor.project_id; Type: ACL; Schema: public
--

GRANT SELECT(project_id) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: COLUMN span_rebuild_cursor.environment_id; Type: ACL; Schema: public
--

GRANT SELECT(environment_id) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: COLUMN span_rebuild_cursor.last_seq; Type: ACL; Schema: public
--

GRANT SELECT(last_seq) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: COLUMN span_rebuild_cursor.updated_at; Type: ACL; Schema: public
--

GRANT UPDATE(updated_at) ON TABLE public.span_rebuild_cursor TO ctxflow_purger;

--
-- Name: COLUMN span_rebuild_cursor.projection_tag; Type: ACL; Schema: public
--

GRANT SELECT(projection_tag) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: COLUMN span_rebuild_cursor.rebuild_seq; Type: ACL; Schema: public
--

GRANT SELECT(rebuild_seq) ON TABLE public.span_rebuild_cursor TO ctxflow_chain_scanner;

--
-- Name: TABLE span_text; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.span_text TO ctxflow_app;
GRANT SELECT,DELETE ON TABLE public.span_text TO ctxflow_purger;

--
-- Name: SEQUENCE span_text_id_seq; Type: ACL; Schema: public
--

GRANT SELECT,USAGE ON SEQUENCE public.span_text_id_seq TO ctxflow_app;

--
-- Name: TABLE usage_counter; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,UPDATE ON TABLE public.usage_counter TO ctxflow_app;

--
-- Name: TABLE "user"; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public."user" TO ctxflow_app;

--
-- Name: TABLE verification; Type: ACL; Schema: public
--

GRANT SELECT,INSERT,DELETE,UPDATE ON TABLE public.verification TO ctxflow_app;

--
-- Name: DEFAULT PRIVILEGES FOR TABLES; Type: DEFAULT ACL; Schema: licensing
--

ALTER DEFAULT PRIVILEGES FOR ROLE ctxflow IN SCHEMA licensing GRANT SELECT,INSERT,DELETE,UPDATE ON TABLES TO ctxflow_app;

--
-- Name: DEFAULT PRIVILEGES FOR SEQUENCES; Type: DEFAULT ACL; Schema: public
--

ALTER DEFAULT PRIVILEGES FOR ROLE ctxflow IN SCHEMA public GRANT SELECT,USAGE ON SEQUENCES TO ctxflow_app;

--
-- Name: DEFAULT PRIVILEGES FOR TABLES; Type: DEFAULT ACL; Schema: public
--

ALTER DEFAULT PRIVILEGES FOR ROLE ctxflow IN SCHEMA public GRANT SELECT,INSERT,DELETE,UPDATE ON TABLES TO ctxflow_app;

--
-- PostgreSQL database dump complete
--

REVOKE CREATE ON SCHEMA public FROM ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger;

-- goose records the migration in the same transaction: give it back its search_path.
RESET search_path;
RESET check_function_bodies;
-- +goose StatementEnd
