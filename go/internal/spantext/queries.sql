-- name: StoresText :one
-- The "Store text" setting of a project.
SELECT store_text FROM project WHERE tenant_id = @tenant_id AND id = @project_id;

-- name: LockStoresText :one
-- The "Store text" setting read FOR SHARE inside the append transaction: a PATCH that switches it off waits for the appends in
-- flight, and an append that comes after it sees off and stores nothing.
SELECT store_text FROM project WHERE tenant_id = @tenant_id AND id = @project_id FOR SHARE;

-- name: InsertSpanTexts :exec
-- Inserts the text rows of an append, in the order of rows: a JSON array of {seq, trace_id, span_id, started_ms,
-- location, position, key, value, bytes, truncated, omitted_keys}. A started_ms of 0 stands for no start time and a
-- null value for no text; omitted_keys is an array on the row that stands for the texts left out by the caps.
INSERT INTO span_text (tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at, location, position,
                       key, value, bytes, truncated, omitted_keys)
SELECT @tenant_id, @project_id, @environment_id, (e.value->>'seq')::bigint, e.value->>'trace_id', e.value->>'span_id',
       CASE WHEN (e.value->>'started_ms')::bigint > 0
            THEN timestamptz 'epoch' + (e.value->>'started_ms')::bigint * interval '1 millisecond' END,
       e.value->>'location', (e.value->>'position')::int, e.value->>'key', e.value->>'value',
       (e.value->>'bytes')::int, (e.value->>'truncated')::boolean,
       CASE WHEN jsonb_typeof(e.value->'omitted_keys') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(e.value->'omitted_keys')) END
FROM jsonb_array_elements(@rows::jsonb) WITH ORDINALITY AS e(value, ord)
ORDER BY e.ord;
