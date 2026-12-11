-- The attributes that name an end user, for the lookup guard of the erasure. It matched only the
-- `user.id` and `enduser.id` keys, so a trace of a user sent as `ctxflow.end_user.id` (the SDK) or
-- as a dialect key was never found. The list is the one the core reads (`endUserKeys` in
-- `server/semconv/dialects`): `ctxflow.end_user.id` and every compat source of it. A test keeps both
-- lists equal. Same signature and callers as before; no backfill (rows come from appends from now on).
CREATE OR REPLACE FUNCTION ctxflow_trace_names_user(p_tenant text, p_project text, p_env text, p_trace text, p_user text)
RETURNS boolean
LANGUAGE sql
STABLE
SET search_path = ''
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
