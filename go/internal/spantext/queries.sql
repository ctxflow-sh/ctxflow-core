-- name: StoresText :one
-- The "Store text" setting of a project.
SELECT store_text FROM project WHERE tenant_id = @tenant_id AND id = @project_id;

-- name: LockStoresText :one
-- The "Store text" setting read FOR SHARE inside the append transaction: a PATCH that switches it off waits for the appends in
-- flight, and an append that comes after it sees off and stores nothing.
SELECT store_text FROM project WHERE tenant_id = @tenant_id AND id = @project_id FOR SHARE;

-- name: TouchSpanTextContents :exec
-- Marks the contents of these hashes as seen now, at most once a day each. The rows are locked in hash order, the order
-- of the deletes of contents, so that they cannot deadlock.
WITH due AS (
    SELECT c.hash FROM span_text_content c
    WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
      AND c.hash = ANY(@hashes::bytea[]) AND c.last_seen_at < now() - interval '1 day'
    ORDER BY c.hash
    FOR NO KEY UPDATE
)
UPDATE span_text_content t SET last_seen_at = now() FROM due
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.hash = due.hash;

-- name: InsertSpanTextContents :exec
-- Stores the contents that the environment does not have yet, from a JSON array of {hash (base64), value, bytes}: the
-- first value received of a hash stays. They go in hash order, so that two appends of the same contents cannot deadlock.
INSERT INTO span_text_content (tenant_id, project_id, environment_id, hash, value, bytes)
SELECT @tenant_id, @project_id, @environment_id, decode(e.value->>'hash', 'base64'), e.value->>'value', (e.value->>'bytes')::int
FROM jsonb_array_elements(@rows::jsonb) AS e(value)
ORDER BY decode(e.value->>'hash', 'base64')
ON CONFLICT (tenant_id, project_id, environment_id, hash) DO NOTHING;

-- name: InsertSpanTexts :exec
-- Inserts the text rows of an append, in the order of rows: a JSON array of {seq, trace_id, span_id, started_ms,
-- location, position, key, value, bytes, truncated, omitted_keys, part, content_hash (base64), part_lead, part_tail}.
-- A started_ms of 0 stands for no start time and a null value for no text of its own; omitted_keys is an array on the
-- row that stands for the texts left out by the caps; the last four are set on a part of a split value.
INSERT INTO span_text (tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at, location, position,
                       key, value, bytes, truncated, omitted_keys, part, content_hash, part_lead, part_tail)
SELECT @tenant_id, @project_id, @environment_id, (e.value->>'seq')::bigint, e.value->>'trace_id', e.value->>'span_id',
       CASE WHEN (e.value->>'started_ms')::bigint > 0
            THEN timestamptz 'epoch' + (e.value->>'started_ms')::bigint * interval '1 millisecond' END,
       e.value->>'location', (e.value->>'position')::int, e.value->>'key', e.value->>'value',
       (e.value->>'bytes')::int, (e.value->>'truncated')::boolean,
       CASE WHEN jsonb_typeof(e.value->'omitted_keys') = 'array'
            THEN ARRAY(SELECT jsonb_array_elements_text(e.value->'omitted_keys')) END,
       (e.value->>'part')::int, decode(e.value->>'content_hash', 'base64'), e.value->>'part_lead', e.value->>'part_tail'
FROM jsonb_array_elements(@rows::jsonb) WITH ORDINALITY AS e(value, ord)
ORDER BY e.ord;
