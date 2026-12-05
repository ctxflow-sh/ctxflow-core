CREATE TABLE "end_user_erasure" (
	"id" text PRIMARY KEY NOT NULL,
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"user_ref" text,
	"requested_by" text,
	"requested_at" timestamp with time zone DEFAULT now() NOT NULL,
	"status" text DEFAULT 'pending' NOT NULL,
	"cancelled_at" timestamp with time zone,
	"cancelled_by" text,
	"done_at" timestamp with time zone,
	"counts" jsonb DEFAULT '{}'::jsonb NOT NULL,
	CONSTRAINT "end_user_erasure_status_ck" CHECK ("end_user_erasure"."status" in ('pending', 'cancelled', 'done')),
	CONSTRAINT "end_user_erasure_user_ref_ck" CHECK (("end_user_erasure"."status" = 'pending') = ("end_user_erasure"."user_ref" is not null))
);
--> statement-breakpoint
CREATE TABLE "end_user_erasure_trace" (
	"erasure_id" text NOT NULL,
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"trace_id" text NOT NULL,
	CONSTRAINT "end_user_erasure_trace_erasure_id_environment_id_trace_id_pk" PRIMARY KEY("erasure_id","environment_id","trace_id")
);
--> statement-breakpoint
CREATE TABLE "end_user_trace" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"user_ref" text NOT NULL,
	"trace_id" text NOT NULL,
	"first_seq" bigint NOT NULL,
	CONSTRAINT "end_user_trace_pk" PRIMARY KEY("tenant_id","project_id","user_ref","environment_id","trace_id")
);
--> statement-breakpoint
ALTER TABLE "purge_audit" DROP CONSTRAINT "purge_audit_scope_ck";--> statement-breakpoint
ALTER TABLE "evidence_event" ADD COLUMN "redacted_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "end_user_erasure" ADD CONSTRAINT "end_user_erasure_project_id_project_id_fk" FOREIGN KEY ("project_id") REFERENCES "public"."project"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "end_user_erasure_trace" ADD CONSTRAINT "end_user_erasure_trace_erasure_id_end_user_erasure_id_fk" FOREIGN KEY ("erasure_id") REFERENCES "public"."end_user_erasure"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "end_user_erasure_trace" ADD CONSTRAINT "end_user_erasure_trace_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "end_user_trace" ADD CONSTRAINT "end_user_trace_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "end_user_erasure_pending_uq" ON "end_user_erasure" USING btree ("tenant_id","project_id","user_ref") WHERE "end_user_erasure"."status" = 'pending';--> statement-breakpoint
CREATE INDEX "end_user_erasure_due_idx" ON "end_user_erasure" USING btree ("requested_at") WHERE "end_user_erasure"."status" = 'pending';--> statement-breakpoint
CREATE INDEX "end_user_erasure_trace_lookup_idx" ON "end_user_erasure_trace" USING btree ("tenant_id","project_id","environment_id","trace_id");--> statement-breakpoint
CREATE INDEX "end_user_trace_first_seq_idx" ON "end_user_trace" USING btree ("tenant_id","project_id","environment_id","first_seq");--> statement-breakpoint
CREATE INDEX "evidence_link_seq_idx" ON "evidence_link" USING btree ("tenant_id","project_id","environment_id","seq");--> statement-breakpoint
ALTER TABLE "purge_audit" ADD CONSTRAINT "purge_audit_scope_ck" CHECK ("purge_audit"."scope" in ('environment', 'project', 'organization', 'end_user'));
CREATE INDEX "end_user_trace_trace_idx" ON "end_user_trace" USING btree ("tenant_id","project_id","environment_id","trace_id");--> statement-breakpoint
-- End-user erasure by user.id (ADR-021, M25 T6). Runs as the owner role (DATABASE_MIGRATION_URL).
-- `end_user_erasure` and `end_user_erasure_trace` are written ONLY by the SECURITY DEFINER
-- functions below (owner ctxflow_purger): the app role reads them and nothing else, so it can
-- neither shorten the grace period (`requested_at` is the server clock) nor name traces to erase.
-- `end_user_trace` (the lookup of the traces of a user, written by appendSpans) is insert and read
-- only for the app role; rows go with their environment, with the retention trim and with the sweep.
ALTER TABLE "end_user_erasure" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "end_user_erasure" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "end_user_erasure_trace" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "end_user_erasure_trace" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "end_user_trace" ENABLE ROW LEVEL SECURITY;
--> statement-breakpoint
ALTER TABLE "end_user_trace" FORCE ROW LEVEL SECURITY;
--> statement-breakpoint
CREATE POLICY "end_user_trace_select" ON "end_user_trace" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "end_user_trace_insert" ON "end_user_trace" FOR INSERT
  WITH CHECK (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
-- The default privileges of 0002 grant everything on a new table: the app keeps INSERT and SELECT.
REVOKE UPDATE, DELETE, TRUNCATE ON "end_user_trace" FROM ctxflow_app;
--> statement-breakpoint
GRANT SELECT, INSERT, DELETE ON "end_user_trace" TO ctxflow_purger;
--> statement-breakpoint
-- The request checks that who asks is a member of the organization (the audit row names them).
GRANT SELECT ("organization_id", "user_id") ON "member" TO ctxflow_purger;
--> statement-breakpoint
CREATE POLICY "erasure_select" ON "end_user_erasure" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
CREATE POLICY "erasure_trace_select" ON "end_user_erasure_trace" FOR SELECT
  USING (
    tenant_id = nullif(current_setting('app.tenant_id', true), '')
    AND project_id = nullif(current_setting('app.project_id', true), '')
  );
--> statement-breakpoint
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON "end_user_erasure", "end_user_erasure_trace" FROM ctxflow_app;
--> statement-breakpoint
GRANT SELECT, INSERT, UPDATE, DELETE ON "end_user_erasure", "end_user_erasure_trace" TO ctxflow_purger;
--> statement-breakpoint
-- The tombstone: the purge role may rewrite these five columns of a ledger row, and the trigger
-- below allows nothing but the tombstone transition, and only for that role.
GRANT UPDATE ("payload", "redacted_at", "trace_id", "span_id", "event_time") ON "evidence_event" TO ctxflow_purger;
--> statement-breakpoint
CREATE FUNCTION ctxflow_evidence_event_guard() RETURNS trigger
LANGUAGE plpgsql
SET search_path = ''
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
--> statement-breakpoint
CREATE TRIGGER "evidence_event_guard" BEFORE UPDATE ON "evidence_event"
  FOR EACH ROW EXECUTE FUNCTION ctxflow_evidence_event_guard();
--> statement-breakpoint
-- The traces of one environment where any span names the user (`user.id` or `enduser.id`): one
-- indexed lookup of `end_user_trace`, which appendSpans fills in the append transaction. Used by the
-- search (SECURITY INVOKER: the app role, under RLS) and by the definer functions (the purge role).
-- True when a live span of the trace carries `user.id` or `enduser.id` = p_user in the ledger. The
-- lookup is only a hint: a row that no ledger span backs (a forged insert) is never acted on, so it
-- cannot get the trace of someone else hidden or tombstoned. Cost: O(spans of the trace).
CREATE FUNCTION ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text)
RETURNS boolean
LANGUAGE sql
STABLE
SET search_path = ''
AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.evidence_event e
    WHERE e.tenant_id = p_tenant AND e.project_id = p_project AND e.environment_id = p_env
      AND e.trace_id = p_trace AND e.kind = 'span' AND e.redacted_at IS NULL
      AND (e.payload -> 'span' -> 'attributes' @>
             jsonb_build_array(jsonb_build_object('key', 'user.id', 'value', jsonb_build_object('stringValue', p_user)))
        OR e.payload -> 'span' -> 'attributes' @>
             jsonb_build_array(jsonb_build_object('key', 'enduser.id', 'value', jsonb_build_object('stringValue', p_user)))))
$$;
--> statement-breakpoint
CREATE FUNCTION ctxflow_end_user_traces(p_tenant text, p_project text, p_env text, p_user text)
RETURNS SETOF text
LANGUAGE sql
STABLE
SET search_path = ''
AS $$
  SELECT t.trace_id
  FROM public.end_user_trace t
  WHERE t.tenant_id = p_tenant AND t.project_id = p_project AND t.user_ref = p_user
    AND t.environment_id = p_env
    AND public.ctxflow_trace_names_user(p_tenant, p_project, p_env, t.trace_id, p_user)
$$;
--> statement-breakpoint
-- A span of a user with a pending erasure that is appended later: its trace joins the request's
-- trace list in the same transaction as the span, so the readers hide it at once (they skip the
-- traces of a pending erasure). Statement level: one probe per batched insert of the lookup.
CREATE FUNCTION ctxflow_end_user_trace_follow() RETURNS trigger
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
--> statement-breakpoint
CREATE TRIGGER "end_user_trace_follow" AFTER INSERT ON "end_user_trace"
  REFERENCING NEW TABLE AS new_rows
  FOR EACH STATEMENT EXECUTE FUNCTION ctxflow_end_user_trace_follow();
--> statement-breakpoint
-- Retention: after the ledger trim, the lookup rows whose trace is entirely cut away (`first_seq`
-- at or below the floor and no event of the trace left) go. A trace that crosses the cut keeps its
-- row, so its user can still be found. Returns the rows deleted.
CREATE FUNCTION ctxflow_end_user_trace_trim(p_tenant text, p_project text, p_env text)
RETURNS integer
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
--> statement-breakpoint
-- Request: records the erasure, finds the traces of every live environment of the project (the
-- lookup), deletes their span_projection rows (rebuildable) and returns, per environment, what was
-- found. The caller then deletes the derived rows of those traces in the same transaction; from
-- then on the normalizer and the projection skip the traces. span_text and the ledger payloads
-- are not touched, so a cancel brings everything back. `p_by` must be a member of the organization. Called inside the caller's `withTenant`
-- transaction: refuses a tenant or project other than the transaction's. Raises 23505 when a
-- request for the user is already pending, P0002 when nothing was found.
CREATE FUNCTION ctxflow_erasure_request(p_tenant text, p_project text, p_user text, p_by text)
RETURNS TABLE (erasure_id text, environment_id text, traces bigint, spans bigint)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
    DELETE FROM public.span_projection s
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
--> statement-breakpoint
-- Cancel: only while pending, inside the grace period and before the sweep started (`scanned`:
-- afterwards it may have begun to tombstone). Marks it cancelled, forgets the traces and returns the environments that had
-- some, for the caller to rebuild their derived data and projection in the same transaction.
CREATE FUNCTION ctxflow_erasure_cancel(p_tenant text, p_project text, p_user text, p_by text)
RETURNS TABLE (environment_id text)
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
END
$$;
--> statement-breakpoint
-- What is due: pending erasures past the grace period (keys only, never the user).
CREATE FUNCTION ctxflow_erasure_due(p_limit integer)
RETURNS TABLE (id text, tenant_id text, project_id text)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = ''
AS $$
  SELECT x.id, x.tenant_id, x.project_id
  FROM public.end_user_erasure x
  WHERE x.status = 'pending' AND x.requested_at <= now() - public.ctxflow_purge_grace()
  ORDER BY x.requested_at, x.id
  LIMIT p_limit
$$;
--> statement-breakpoint
-- One bounded step of a due erasure (ADR-021): the first call also copies from the lookup the traces
-- of the user that the request does not list yet, in each live environment (a safety net: spans
-- appended after the request already join the list through a trigger); then, up
-- to p_batch rows per call, it tombstones the ledger rows of the traces (payload replaced,
-- redacted_at set, trace_id, span_id and event_time cleared; hash, content_hash, seq and
-- received_at stay), deletes their span_text and their span_projection rows. `complete` is true when
-- nothing is left; `environment_ids` then lists the environments whose derived data the caller
-- rebuilds before it calls ctxflow_erasure_finish. Raises when the erasure is not pending and due.
CREATE FUNCTION ctxflow_erasure_step(p_id text, p_batch integer)
RETURNS TABLE (rows_done bigint, complete boolean, environment_ids text[])
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
      JOIN public.span_projection s
        ON s.tenant_id = t.tenant_id AND s.project_id = t.project_id
       AND s.environment_id = t.environment_id AND s.trace_id = t.trace_id
      WHERE t.erasure_id = p_id
      LIMIT v_left
    ), done AS (
      DELETE FROM public.span_projection s WHERE s.id IN (SELECT id FROM picked) RETURNING 1)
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
--> statement-breakpoint
-- Finish: when no ledger row, text row or projection row of the traces is left, marks the erasure
-- done, forgets the user and the traces, and writes the audit row (counts only, no user data).
-- Returns false when something is left (a span that arrived since the last step): the sweep steps again.
CREATE FUNCTION ctxflow_erasure_finish(p_id text)
RETURNS boolean
LANGUAGE plpgsql
SECURITY DEFINER
SET search_path = ''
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
       JOIN public.span_projection s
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
--> statement-breakpoint
-- ACL first, owner after (see 0010).
REVOKE ALL ON FUNCTION ctxflow_trace_names_user(text, text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_trace_names_user(text, text, text, text, text) TO ctxflow_app, ctxflow_purger;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_end_user_traces(text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_end_user_traces(text, text, text, text) TO ctxflow_app, ctxflow_purger;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_end_user_trace_follow() FROM PUBLIC;

--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_end_user_trace_trim(text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_end_user_trace_trim(text, text, text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_erasure_request(text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_erasure_request(text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_erasure_cancel(text, text, text, text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_erasure_cancel(text, text, text, text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_erasure_due(integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_erasure_due(integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_erasure_step(text, integer) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_erasure_step(text, integer) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_erasure_finish(text) FROM PUBLIC;
--> statement-breakpoint
GRANT EXECUTE ON FUNCTION ctxflow_erasure_finish(text) TO ctxflow_app;
--> statement-breakpoint
REVOKE ALL ON FUNCTION ctxflow_evidence_event_guard() FROM PUBLIC;
--> statement-breakpoint
GRANT CREATE ON SCHEMA public TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_end_user_trace_follow() OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_end_user_trace_trim(text, text, text) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_erasure_request(text, text, text, text) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_erasure_cancel(text, text, text, text) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_erasure_due(integer) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_erasure_step(text, integer) OWNER TO ctxflow_purger;
--> statement-breakpoint
ALTER FUNCTION ctxflow_erasure_finish(text) OWNER TO ctxflow_purger;
--> statement-breakpoint
REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
--> statement-breakpoint
-- Backfill: the spans already in the ledger (before this release) get their lookup rows, so the
-- erasure finds them. A one-time scan, run as the purge role (BYPASSRLS: the ledger is under RLS).
SET LOCAL ROLE ctxflow_purger;
--> statement-breakpoint
INSERT INTO "end_user_trace" (tenant_id, project_id, environment_id, user_ref, trace_id, first_seq)
  SELECT e.tenant_id, e.project_id, e.environment_id, a.value #>> '{value,stringValue}', e.trace_id, min(e.seq)
  FROM "evidence_event" e
  CROSS JOIN LATERAL jsonb_array_elements(e.payload -> 'span' -> 'attributes') AS a(value)
  WHERE e.kind = 'span' AND e.trace_id IS NOT NULL AND e.redacted_at IS NULL
    AND a.value ->> 'key' IN ('user.id', 'enduser.id')
    AND coalesce(a.value #>> '{value,stringValue}', '') <> ''
    AND octet_length(a.value #>> '{value,stringValue}') <= 1024
  GROUP BY e.tenant_id, e.project_id, e.environment_id, a.value #>> '{value,stringValue}', e.trace_id
  ON CONFLICT DO NOTHING;
--> statement-breakpoint
RESET ROLE;
--> statement-breakpoint
-- Guard (same as 0006 and 0076, repeated): the app role still cannot rewrite or delete evidence,
-- cannot write the erasure tables, and PUBLIC cannot run the definer functions.
DO $$
DECLARE
  bad text;
BEGIN
  SELECT string_agg(c.relname, ', ') INTO bad
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = 'public' AND c.relkind = 'r'
    AND c.relname IN ('end_user_erasure', 'end_user_erasure_trace', 'end_user_trace')
    AND NOT (c.relrowsecurity AND c.relforcerowsecurity);
  IF bad IS NOT NULL THEN
    RAISE EXCEPTION 'row-level security is not enabled and forced on: %', bad;
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.evidence_event', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.evidence_event', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not have UPDATE, DELETE or TRUNCATE on evidence_event';
  END IF;
  IF has_column_privilege('ctxflow_app', 'public.evidence_event', 'payload', 'UPDATE')
     OR has_column_privilege('ctxflow_app', 'public.evidence_event', 'redacted_at', 'UPDATE') THEN
    RAISE EXCEPTION 'ctxflow_app must not update evidence_event columns';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.end_user_erasure', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.end_user_erasure', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.end_user_erasure', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.end_user_erasure_trace', 'INSERT')
     OR has_table_privilege('ctxflow_app', 'public.end_user_erasure_trace', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.end_user_erasure_trace', 'DELETE') THEN
    RAISE EXCEPTION 'ctxflow_app must only read the erasure tables';
  END IF;
  IF has_table_privilege('ctxflow_app', 'public.end_user_trace', 'UPDATE')
     OR has_table_privilege('ctxflow_app', 'public.end_user_trace', 'DELETE')
     OR has_table_privilege('ctxflow_app', 'public.end_user_trace', 'TRUNCATE') THEN
    RAISE EXCEPTION 'ctxflow_app must only insert and read end_user_trace';
  END IF;
  IF has_function_privilege('public', 'public.ctxflow_erasure_request(text, text, text, text)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_erasure_step(text, integer)', 'EXECUTE')
     OR has_function_privilege('public', 'public.ctxflow_erasure_finish(text)', 'EXECUTE') THEN
    RAISE EXCEPTION 'the erasure functions are executable by PUBLIC';
  END IF;
END
$$;
