-- +goose Up
-- +goose StatementBegin
-- The notification centre.
--
-- notification holds events: something that happened. A condition (a state such as a quota that is over) is not stored,
-- it is computed when it is read. notification_receipt holds what one user did with either of the two: read, archived,
-- deleted. An event is read (or archived) while that happened at or after its last_at, so a repeated event is unread and
-- back in the inbox with no write to the receipts.
CREATE TABLE public.notification (
    id text NOT NULL,
    tenant_id text,
    project_id text,
    environment_id text,
    -- With a value, only that user sees the event.
    user_id text,
    kind text NOT NULL,
    severity text NOT NULL,
    -- One live row per scope, kind and key; '' is a row per event.
    dedup_key text NOT NULL DEFAULT ''::text,
    title text NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    link text DEFAULT ''::text NOT NULL,
    action_label text DEFAULT ''::text NOT NULL,
    -- Resource ids only: never end-user data, text or trace ids.
    params jsonb DEFAULT '{}'::jsonb NOT NULL,
    occurrences integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_at timestamp with time zone DEFAULT now() NOT NULL,
    -- Hidden from every read from this moment on.
    expires_at timestamp with time zone,
    resolved_at timestamp with time zone,
    CONSTRAINT notification_pkey PRIMARY KEY (id),
    CONSTRAINT notification_kind_ck CHECK ((kind ~ '^[a-z_]+(\.[a-z_]+)+$'::text)),
    CONSTRAINT notification_severity_ck CHECK ((severity = ANY (ARRAY['info'::text, 'warning'::text, 'critical'::text]))),
    CONSTRAINT notification_scope_ck CHECK (((project_id IS NULL OR tenant_id IS NOT NULL) AND (environment_id IS NULL OR project_id IS NOT NULL))),
    CONSTRAINT notification_tenant_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE,
    CONSTRAINT notification_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT notification_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT notification_user_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX notification_dedup_uq ON public.notification USING btree (kind, COALESCE(tenant_id, ''::text), COALESCE(project_id, ''::text), COALESCE(environment_id, ''::text), COALESCE(user_id, ''::text), dedup_key) WHERE (dedup_key <> ''::text);

-- The list of an organization, of a user's personal events and of the instance, newest first.
CREATE INDEX notification_tenant_idx ON public.notification USING btree (tenant_id, last_at DESC, id);
CREATE INDEX notification_user_idx ON public.notification USING btree (user_id, last_at DESC, id) WHERE (user_id IS NOT NULL);
CREATE INDEX notification_instance_idx ON public.notification USING btree (last_at DESC, id) WHERE ((tenant_id IS NULL) AND (user_id IS NULL));
CREATE INDEX notification_expires_idx ON public.notification USING btree (expires_at) WHERE (expires_at IS NOT NULL);

CREATE TABLE public.notification_receipt (
    user_id text NOT NULL,
    -- The organization of the event or of the condition; null for an instance or a personal one.
    tenant_id text,
    notification_id text,
    condition_key text,
    read_at timestamp with time zone,
    archived_at timestamp with time zone,
    deleted_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT notification_receipt_target_ck CHECK (((notification_id IS NULL) <> (condition_key IS NULL))),
    CONSTRAINT notification_receipt_user_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE CASCADE,
    CONSTRAINT notification_receipt_tenant_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE,
    CONSTRAINT notification_receipt_notification_fk FOREIGN KEY (notification_id) REFERENCES public.notification(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX notification_receipt_event_uq ON public.notification_receipt USING btree (user_id, notification_id) WHERE (notification_id IS NOT NULL);
CREATE UNIQUE INDEX notification_receipt_condition_uq ON public.notification_receipt USING btree (user_id, condition_key) WHERE (condition_key IS NOT NULL);
-- The deletion of an event or of an organization takes its receipts with it; the purge finds the old condition ones.
CREATE INDEX notification_receipt_notification_idx ON public.notification_receipt USING btree (notification_id) WHERE (notification_id IS NOT NULL);
CREATE INDEX notification_receipt_tenant_idx ON public.notification_receipt USING btree (tenant_id) WHERE (tenant_id IS NOT NULL);
CREATE INDEX notification_receipt_stale_idx ON public.notification_receipt USING btree (updated_at) WHERE (condition_key IS NOT NULL);

ALTER TABLE ONLY public.notification FORCE ROW LEVEL SECURITY;
ALTER TABLE public.notification ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.notification_receipt FORCE ROW LEVEL SECURITY;
ALTER TABLE public.notification_receipt ENABLE ROW LEVEL SECURITY;

-- A tenant sees and writes its own rows only. Instance and personal rows have no tenant: they are read and written with
-- no tenant set, and no tenant sees them.
CREATE POLICY tenant_isolation ON public.notification
    USING ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)))
    WITH CHECK ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));
CREATE POLICY tenant_isolation ON public.notification_receipt
    USING ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)))
    WITH CHECK ((tenant_id IS NOT DISTINCT FROM NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

-- The live events one user has in one scope, not deleted by them, with their marks: the organization of p_tenant, or
-- with no p_tenant the personal events of p_viewer and, with p_instance, those of the instance. An event is read or
-- archived when that happened at or after its last_at, and deleted when that happened after it was created. The events
-- of a deleted organization, project or environment are hidden from the deletion on: the rows stay, so they come back
-- when it is restored.
--
-- Each filter is off when null: p_id (that one event), p_severity, p_read, p_archived, and the cursor (p_after_at with
-- p_after_id: what comes after that event, newest first). Each scope has its own branch, which applies the filters and
-- takes its first p_limit rows (all of them when null) in the order of its index, so that a page stops as soon as it is
-- full. The reader merges the branches with the same order and limit.
--
-- It runs as the caller, so row-level security applies, and it names every object with its schema. It has no
-- SET search_path on purpose: a function with a SET clause is never inlined into the query that reads it, and the
-- arguments could not narrow the plan.
CREATE FUNCTION public.ctxflow_notification_visible(p_tenant text, p_viewer text, p_instance boolean, p_id text,
    p_severity text, p_read boolean, p_archived boolean, p_after_at timestamp with time zone, p_after_id text,
    p_limit integer)
    RETURNS TABLE(id text, severity text, last_at timestamp with time zone, is_read boolean, is_archived boolean)
    LANGUAGE sql STABLE
    AS $$
  (SELECT o.id, o.severity, o.last_at, COALESCE(r.read_at >= o.last_at, false),
      COALESCE(r.archived_at >= o.last_at, false)
    FROM public.notification o
    LEFT JOIN public.notification_receipt r ON r.notification_id = o.id AND r.user_id = p_viewer
    WHERE o.tenant_id = p_tenant AND (o.user_id IS NULL OR o.user_id = p_viewer)
      AND NOT EXISTS (SELECT 1 FROM public.organization_deletion d WHERE d.tenant_id = o.tenant_id)
      AND (o.project_id IS NULL OR EXISTS (SELECT 1 FROM public.project pr
        WHERE pr.tenant_id = o.tenant_id AND pr.id = o.project_id AND pr.deleted_at IS NULL))
      AND (o.environment_id IS NULL OR EXISTS (SELECT 1 FROM public.environment e
        WHERE e.tenant_id = o.tenant_id AND e.id = o.environment_id AND e.deleted_at IS NULL))
      AND (o.expires_at IS NULL OR o.expires_at > now())
      AND (r.deleted_at IS NULL OR r.deleted_at < o.created_at)
      AND (p_id IS NULL OR o.id = p_id)
      AND (p_severity IS NULL OR o.severity = p_severity)
      AND (p_read IS NULL OR COALESCE(r.read_at >= o.last_at, false) = p_read)
      AND (p_archived IS NULL OR COALESCE(r.archived_at >= o.last_at, false) = p_archived)
      AND o.last_at <= COALESCE(p_after_at, 'infinity')
      AND (o.last_at < COALESCE(p_after_at, 'infinity') OR o.id > p_after_id)
    ORDER BY o.last_at DESC, o.id
    LIMIT p_limit)
  UNION ALL
  (SELECT p.id, p.severity, p.last_at, COALESCE(r.read_at >= p.last_at, false),
      COALESCE(r.archived_at >= p.last_at, false)
    FROM public.notification p
    LEFT JOIN public.notification_receipt r ON r.notification_id = p.id AND r.user_id = p_viewer
    WHERE p_tenant IS NULL AND p.user_id = p_viewer AND p.tenant_id IS NULL
      AND (p.expires_at IS NULL OR p.expires_at > now())
      AND (r.deleted_at IS NULL OR r.deleted_at < p.created_at)
      AND (p_id IS NULL OR p.id = p_id)
      AND (p_severity IS NULL OR p.severity = p_severity)
      AND (p_read IS NULL OR COALESCE(r.read_at >= p.last_at, false) = p_read)
      AND (p_archived IS NULL OR COALESCE(r.archived_at >= p.last_at, false) = p_archived)
      AND p.last_at <= COALESCE(p_after_at, 'infinity')
      AND (p.last_at < COALESCE(p_after_at, 'infinity') OR p.id > p_after_id)
    ORDER BY p.last_at DESC, p.id
    LIMIT p_limit)
  UNION ALL
  (SELECT i.id, i.severity, i.last_at, COALESCE(r.read_at >= i.last_at, false),
      COALESCE(r.archived_at >= i.last_at, false)
    FROM public.notification i
    LEFT JOIN public.notification_receipt r ON r.notification_id = i.id AND r.user_id = p_viewer
    WHERE p_tenant IS NULL AND p_instance AND i.tenant_id IS NULL AND i.user_id IS NULL
      AND (i.expires_at IS NULL OR i.expires_at > now())
      AND (r.deleted_at IS NULL OR r.deleted_at < i.created_at)
      AND (p_id IS NULL OR i.id = p_id)
      AND (p_severity IS NULL OR i.severity = p_severity)
      AND (p_read IS NULL OR COALESCE(r.read_at >= i.last_at, false) = p_read)
      AND (p_archived IS NULL OR COALESCE(r.archived_at >= i.last_at, false) = p_archived)
      AND i.last_at <= COALESCE(p_after_at, 'infinity')
      AND (i.last_at < COALESCE(p_after_at, 'infinity') OR i.id > p_after_id)
    ORDER BY i.last_at DESC, i.id
    LIMIT p_limit)
$$;

REVOKE ALL ON FUNCTION public.ctxflow_notification_visible(text, text, boolean, text, text, boolean, boolean, timestamp with time zone, text, integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_notification_visible(text, text, boolean, text, text, boolean, boolean, timestamp with time zone, text, integer) TO ctxflow_app;

-- The app never deletes: deleting a notification hides it for one user. Rows go with their owner (the cascades) and
-- through the purge function of the purger role (BYPASSRLS), which crosses tenants.
GRANT SELECT, DELETE ON TABLE public.notification TO ctxflow_purger;
GRANT SELECT, DELETE ON TABLE public.notification_receipt TO ctxflow_purger;
REVOKE DELETE ON TABLE public.notification FROM ctxflow_app;
REVOKE DELETE ON TABLE public.notification_receipt FROM ctxflow_app;

GRANT CREATE ON SCHEMA public TO ctxflow_purger;

-- Deletes up to p_limit rows: the expired events, then the oldest events above the count of their organization, of the
-- instance or of a user, then the receipts of conditions not changed for p_receipt_days days. The receipts of a deleted
-- event go with it. Returns how many events and receipts it deleted itself.
--
-- It crosses organizations with the rights of the purger, so it does not trust its caller: a step deletes from 1 to 1000
-- rows, and a count or an age below 1, which would delete everything, is an error.
CREATE FUNCTION public.ctxflow_notification_purge(p_limit integer, p_tenant_max integer, p_instance_max integer, p_user_max integer, p_receipt_days integer) RETURNS bigint
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO ''
    AS $$
DECLARE
  v_limit bigint := least(greatest(p_limit, 1), 1000);
  v_total bigint := 0;
  v_n bigint;
BEGIN
  IF (p_tenant_max >= 1 AND p_instance_max >= 1 AND p_user_max >= 1 AND p_receipt_days >= 1) IS NOT TRUE THEN
    RAISE EXCEPTION 'ctxflow_notification_purge: the counts kept and the days of the receipts are at least 1';
  END IF;

  DELETE FROM public.notification x
  WHERE x.id IN (
    SELECT n.id FROM public.notification n
    WHERE n.expires_at IS NOT NULL AND n.expires_at <= now()
    ORDER BY n.expires_at
    LIMIT v_limit);
  GET DIAGNOSTICS v_n = ROW_COUNT;
  v_total := v_total + v_n;

  IF v_total < v_limit THEN
    -- Only live events are left to count: a step reaches this only when the delete above took every expired one.
    -- There is no counter, so a step reads the events of every organization and user to know which are past their count:
    -- it finds the organizations and users by skipping from one to the next on their index, reads and orders each one
    -- on its own (the instance is one scope) and drops the newest that are kept. Only the rows left are ranked against
    -- each other, and of those the oldest go first. The table is never ordered or ranked as a whole.
    WITH RECURSIVE organizations AS (
      (SELECT n.tenant_id FROM public.notification n WHERE n.tenant_id IS NOT NULL ORDER BY n.tenant_id LIMIT 1)
      UNION ALL
      SELECT (SELECT n.tenant_id FROM public.notification n WHERE n.tenant_id > o.tenant_id
          ORDER BY n.tenant_id LIMIT 1)
      FROM organizations o WHERE o.tenant_id IS NOT NULL
    ), users AS (
      (SELECT n.user_id FROM public.notification n WHERE n.user_id IS NOT NULL ORDER BY n.user_id LIMIT 1)
      UNION ALL
      SELECT (SELECT n.user_id FROM public.notification n WHERE n.user_id > u.user_id ORDER BY n.user_id LIMIT 1)
      FROM users u WHERE u.user_id IS NOT NULL
    )
    DELETE FROM public.notification x
    WHERE x.id IN (
      SELECT excess.id FROM (
        SELECT e.id, e.last_at
        FROM organizations s
        CROSS JOIN LATERAL (
          SELECT n.id, n.last_at FROM public.notification n WHERE n.tenant_id = s.tenant_id
          ORDER BY n.last_at DESC, n.id OFFSET p_tenant_max) e
        UNION ALL
        (SELECT n.id, n.last_at FROM public.notification n WHERE n.tenant_id IS NULL AND n.user_id IS NULL
          ORDER BY n.last_at DESC, n.id OFFSET p_instance_max)
        UNION ALL
        SELECT e.id, e.last_at
        FROM users s
        CROSS JOIN LATERAL (
          SELECT n.id, n.last_at FROM public.notification n WHERE n.user_id = s.user_id AND n.tenant_id IS NULL
          ORDER BY n.last_at DESC, n.id OFFSET p_user_max) e
      ) excess
      ORDER BY excess.last_at
      LIMIT v_limit - v_total);
    GET DIAGNOSTICS v_n = ROW_COUNT;
    v_total := v_total + v_n;
  END IF;

  IF v_total < v_limit THEN
    DELETE FROM public.notification_receipt x
    WHERE x.ctid = ANY (ARRAY(
      SELECT r.ctid FROM public.notification_receipt r
      WHERE r.condition_key IS NOT NULL AND r.updated_at < now() - make_interval(days => p_receipt_days)
      ORDER BY r.updated_at
      LIMIT v_limit - v_total));
    GET DIAGNOSTICS v_n = ROW_COUNT;
    v_total := v_total + v_n;
  END IF;
  RETURN v_total;
END
$$;

REVOKE ALL ON FUNCTION public.ctxflow_notification_purge(integer, integer, integer, integer, integer) FROM PUBLIC;
GRANT ALL ON FUNCTION public.ctxflow_notification_purge(integer, integer, integer, integer, integer) TO ctxflow_app;
ALTER FUNCTION public.ctxflow_notification_purge(integer, integer, integer, integer, integer) OWNER TO ctxflow_purger;

REVOKE CREATE ON SCHEMA public FROM ctxflow_purger;
-- +goose StatementEnd
