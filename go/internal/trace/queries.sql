-- name: ProjectionState :one
-- Where the span projection of a chain stands against its ledger head. Read only.
SELECT h.seq AS head_seq, COALESCE(c.last_seq, 0)::bigint AS last_seq
FROM evidence_chain_head h
LEFT JOIN span_rebuild_cursor c
  ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id;

-- name: ListSpansNewest :many
-- Candidate rows of a received-time sort, in index order (span_received_desc_idx): the window, the filters and the
-- keyset, cut to the first candidates + 1 rows; superseded says that a later version of the span exists. The caller drops the
-- superseded rows, so only the candidates are probed for newer versions.
SELECT c.trace_ref, c.span_ref, c.trace_id, c.span_id, c.parent_span_id, c.name, c.kind, c.service_name, c.scope_name, c.scope_version, c.started_at, c.ended_at, c.received_at, c.duration_ms, c.status, NULL AS sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = c.tenant_id AND later.project_id = c.project_id
            AND later.environment_id = c.environment_id AND later.trace_id = c.trace_id
            AND later.span_id = c.span_id AND later.seq > c.seq) AS superseded
FROM (
  SELECT s.tenant_id, s.project_id, s.environment_id, s.seq, s.trace_ref, s.span_ref, s.trace_id, s.span_id, s.parent_span_id, s.name, s.kind, s.service_name, s.scope_name, s.scope_version, s.started_at, s.ended_at, s.received_at, s.duration_ms, s.status
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @floor_at
    AND s.received_at >= @from_at AND s.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR s.trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('span_id')::text IS NULL OR s.span_id = sqlc.narg('span_id')::text)
    AND (NOT @has_bound::bool OR s.received_at <= @bound_at)
    AND (sqlc.narg('service')::text IS NULL OR s.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR s.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR s.name ILIKE sqlc.narg('term')::text OR s.trace_id ILIKE sqlc.narg('term')::text
         OR s.span_id ILIKE sqlc.narg('term')::text)
    AND (NOT @has_after::bool
         OR (s.received_at < @after_at OR (s.received_at = @after_at AND s.span_ref > @after_ref::text)))
  ORDER BY s.received_at DESC NULLS LAST, s.span_ref ASC
  LIMIT @max_rows::int
) c
ORDER BY c.received_at DESC NULLS LAST, c.span_ref ASC;

-- name: ListSpansOldest :many
-- Candidate rows of a received-time sort, in index order (span_received_desc_idx): the window, the filters and the
-- keyset, cut to the first candidates + 1 rows; superseded says that a later version of the span exists. The caller drops the
-- superseded rows, so only the candidates are probed for newer versions.
SELECT c.trace_ref, c.span_ref, c.trace_id, c.span_id, c.parent_span_id, c.name, c.kind, c.service_name, c.scope_name, c.scope_version, c.started_at, c.ended_at, c.received_at, c.duration_ms, c.status, NULL AS sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = c.tenant_id AND later.project_id = c.project_id
            AND later.environment_id = c.environment_id AND later.trace_id = c.trace_id
            AND later.span_id = c.span_id AND later.seq > c.seq) AS superseded
FROM (
  SELECT s.tenant_id, s.project_id, s.environment_id, s.seq, s.trace_ref, s.span_ref, s.trace_id, s.span_id, s.parent_span_id, s.name, s.kind, s.service_name, s.scope_name, s.scope_version, s.started_at, s.ended_at, s.received_at, s.duration_ms, s.status
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @floor_at
    AND s.received_at >= @from_at AND s.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR s.trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('span_id')::text IS NULL OR s.span_id = sqlc.narg('span_id')::text)
    AND (NOT @has_bound::bool OR s.received_at >= @bound_at)
    AND (sqlc.narg('service')::text IS NULL OR s.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR s.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR s.name ILIKE sqlc.narg('term')::text OR s.trace_id ILIKE sqlc.narg('term')::text
         OR s.span_id ILIKE sqlc.narg('term')::text)
    AND (NOT @has_after::bool
         OR (s.received_at > @after_at OR (s.received_at = @after_at AND s.span_ref > @after_ref::text)))
  ORDER BY s.received_at ASC NULLS LAST, s.span_ref ASC
  LIMIT @max_rows::int
) c
ORDER BY c.received_at ASC NULLS LAST, c.span_ref ASC;

-- name: ListSpansByDuration :many
-- Candidate rows of the duration sort (a window of one day at most): sorted in memory, cut to the first candidates + 1 rows.
SELECT k.trace_ref, k.span_ref, k.trace_id, k.span_id, k.parent_span_id, k.name, k.kind, k.service_name, k.scope_name, k.scope_version, k.started_at, k.ended_at, k.received_at, k.duration_ms, k.status, k.sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = k.tenant_id AND later.project_id = k.project_id
            AND later.environment_id = k.environment_id AND later.trace_id = k.trace_id
            AND later.span_id = k.span_id AND later.seq > k.seq) AS superseded
FROM (
  SELECT * FROM (
    SELECT n.tenant_id, n.project_id, n.environment_id, n.seq, n.trace_ref, n.span_ref, n.trace_id, n.span_id, n.parent_span_id, n.name, n.kind, n.service_name, n.scope_name, n.scope_version, n.started_at, n.ended_at, n.received_at, n.duration_ms, n.status, (CASE WHEN TRUE THEN n.duration_ms END) AS sort_num
    FROM span n
    WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at
    AND n.received_at >= @from_at AND n.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR n.trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('span_id')::text IS NULL OR n.span_id = sqlc.narg('span_id')::text)
      AND (sqlc.narg('service')::text IS NULL OR n.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR n.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR n.name ILIKE sqlc.narg('term')::text OR n.trace_id ILIKE sqlc.narg('term')::text
         OR n.span_id ILIKE sqlc.narg('term')::text)
  ) s
  WHERE (NOT @has_after::bool
     OR (@after_null::bool AND s.sort_num IS NULL AND span_ref > @after_ref::text)
     OR (NOT @after_null::bool AND ((@ascending::bool AND s.sort_num > @after_num::float8) OR (NOT @ascending::bool AND s.sort_num < @after_num::float8) OR s.sort_num IS NULL
                                OR (s.sort_num = @after_num::float8 AND span_ref > @after_ref::text))))
  ORDER BY CASE WHEN @ascending::bool THEN s.sort_num END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN s.sort_num END DESC NULLS LAST, span_ref ASC
  LIMIT @max_rows::int
) k
ORDER BY CASE WHEN @ascending::bool THEN k.sort_num END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_num END DESC NULLS LAST, k.span_ref ASC;

-- name: ListSpansByText :many
-- Candidate rows of the name, service and status sorts (a window of one day at most), as ListSpansByDuration.
SELECT k.trace_ref, k.span_ref, k.trace_id, k.span_id, k.parent_span_id, k.name, k.kind, k.service_name, k.scope_name, k.scope_version, k.started_at, k.ended_at, k.received_at, k.duration_ms, k.status, NULL AS sort_num, k.sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = k.tenant_id AND later.project_id = k.project_id
            AND later.environment_id = k.environment_id AND later.trace_id = k.trace_id
            AND later.span_id = k.span_id AND later.seq > k.seq) AS superseded
FROM (
  SELECT * FROM (
    SELECT n.tenant_id, n.project_id, n.environment_id, n.seq, n.trace_ref, n.span_ref, n.trace_id, n.span_id, n.parent_span_id, n.name, n.kind, n.service_name, n.scope_name, n.scope_version, n.started_at, n.ended_at, n.received_at, n.duration_ms, n.status,
           CASE @field::text WHEN 'name' THEN lower(n.name) COLLATE "C" WHEN 'service' THEN lower(n.service_name) COLLATE "C"
         ELSE n.status COLLATE "C" END AS sort_txt
    FROM span n
    WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at
    AND n.received_at >= @from_at AND n.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR n.trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('span_id')::text IS NULL OR n.span_id = sqlc.narg('span_id')::text)
      AND (sqlc.narg('service')::text IS NULL OR n.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR n.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR n.name ILIKE sqlc.narg('term')::text OR n.trace_id ILIKE sqlc.narg('term')::text
         OR n.span_id ILIKE sqlc.narg('term')::text)
  ) s
  WHERE (NOT @has_after::bool
     OR (@after_null::bool AND s.sort_txt IS NULL AND span_ref > @after_ref::text)
     OR (NOT @after_null::bool AND ((@ascending::bool AND s.sort_txt > @after_txt::text) OR (NOT @ascending::bool AND s.sort_txt < @after_txt::text) OR s.sort_txt IS NULL
                                OR (s.sort_txt = @after_txt::text AND span_ref > @after_ref::text))))
  ORDER BY CASE WHEN @ascending::bool THEN s.sort_txt END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN s.sort_txt END DESC NULLS LAST, span_ref ASC
  LIMIT @max_rows::int
) k
ORDER BY CASE WHEN @ascending::bool THEN k.sort_txt END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_txt END DESC NULLS LAST, k.span_ref ASC;

-- name: TextAnchorSpan :many
-- The text sort value of the latest version of one span in the window (zero or one row).
SELECT (CASE WHEN @by_name::bool THEN lower(t.name) COLLATE "C" ELSE lower(t.service_name) COLLATE "C" END) AS value
FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id) n.name, n.service_name
  FROM span n
  WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at AND n.trace_ref = @trace_ref AND n.span_ref = @span_ref
    AND n.received_at >= @from_at AND n.received_at < @to_at
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) t;

-- name: ListTracesAll :many
-- One page of trace summaries over the latest version of each span received in the window, no filter. kind: ts (the received time), num or txt; field: the sort field (received, duration, spans, errors, name, service).
WITH grouped AS MATERIALIZED (
  SELECT s.trace_ref AS trace_ref,
         min(s.trace_id)::text AS trace_id,
         min(s.started_at) AS first_started_at,
         max(s.ended_at) AS last_ended_at,
         max(s.received_at) AS last_received_at,
         (CASE WHEN max(s.ended_at) >= min(s.started_at)
               THEN (extract(epoch FROM (max(s.ended_at) - min(s.started_at))) * 1000)::float8 END) AS duration_ms,
         count(*)::int AS span_count,
         (count(*) FILTER (WHERE s.status = 'error'))::int AS error_count,
         (count(*) FILTER (WHERE s.parent_span_id IS NULL))::int AS root_count,
         coalesce((array_agg(DISTINCT s.service_name COLLATE "C" ORDER BY s.service_name COLLATE "C")
                   FILTER (WHERE s.service_name IS NOT NULL))[1:20], ARRAY[]::text[])::text[] AS service_names,
         (array_agg(DISTINCT s.name COLLATE "C" ORDER BY s.name COLLATE "C"))[1:20]::text[] AS span_names,
         (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1]::text AS name
  FROM (
    SELECT DISTINCT ON (n.trace_id, n.span_id) n.trace_ref, n.trace_id, n.span_id, n.name, n.status, n.parent_span_id, n.service_name, n.started_at, n.ended_at, n.received_at
    FROM span n
    WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at
    AND n.received_at >= @from_at AND n.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR n.trace_id = sqlc.narg('trace_id')::text)
    ORDER BY n.trace_id, n.span_id, n.seq DESC
  ) s
  GROUP BY s.trace_ref
), keyed AS (
  SELECT g.*,
         (CASE @field::text WHEN 'duration' THEN g.duration_ms WHEN 'spans' THEN g.span_count::float8
                            WHEN 'errors' THEN g.error_count::float8 END) AS sort_num,
         (CASE @field::text WHEN 'name' THEN lower(g.name) COLLATE "C"
                            WHEN 'service' THEN lower(g.service_names[1]) COLLATE "C" END) AS sort_txt
  FROM grouped g
)
SELECT k.trace_ref, k.trace_id, k.first_started_at, k.last_ended_at, k.last_received_at, k.duration_ms, k.span_count, k.error_count, k.root_count, k.service_names, k.span_names, k.name, k.sort_num, k.sort_txt, NULL AS beyond
FROM keyed k
WHERE (NOT @has_after::bool
   OR (@after_null::bool AND k.trace_ref > @after_ref::text AND (
         (@kind::text = 'ts' AND k.last_received_at IS NULL) OR (@kind::text = 'num' AND k.sort_num IS NULL)
         OR (@kind::text = 'txt' AND k.sort_txt IS NULL)))
   OR (NOT @after_null::bool AND (
         (@kind::text = 'ts' AND ((@ascending::bool AND k.last_received_at > (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond')) OR (NOT @ascending::bool AND k.last_received_at < (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond'))
             OR k.last_received_at = (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') AND k.trace_ref > @after_ref::text))
         OR (@kind::text = 'num' AND ((@ascending::bool AND k.sort_num > @after_num::float8) OR (NOT @ascending::bool AND k.sort_num < @after_num::float8)
             OR k.sort_num IS NULL OR (k.sort_num = @after_num::float8 AND k.trace_ref > @after_ref::text)))
         OR (@kind::text = 'txt' AND ((@ascending::bool AND k.sort_txt > @after_txt::text) OR (NOT @ascending::bool AND k.sort_txt < @after_txt::text)
             OR k.sort_txt IS NULL OR (k.sort_txt = @after_txt::text AND k.trace_ref > @after_ref::text))))))
ORDER BY CASE WHEN @kind::text = 'ts' AND @ascending::bool THEN k.last_received_at END ASC NULLS LAST,
         CASE WHEN @kind::text = 'ts' AND NOT @ascending::bool THEN k.last_received_at END DESC NULLS LAST,
         CASE WHEN @ascending::bool THEN k.sort_num END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_num END DESC NULLS LAST,
         CASE WHEN @ascending::bool THEN k.sort_txt END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_txt END DESC NULLS LAST,
         k.trace_ref ASC
LIMIT @page_limit::int;

-- name: ListTracesFiltered :many
-- As ListTracesAll for a query with filters: the candidates are the traces with a matching span at its latest
-- receipt in the window, summarized over the latest receipt of each of their spans (kept when in the window).
WITH latest_in_window AS (
  SELECT DISTINCT ON (n.trace_id, n.span_id) n.trace_ref, n.trace_id, n.span_id, n.name, n.status, n.service_name
  FROM span n
  WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at
    AND n.received_at >= @from_at AND n.received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR n.trace_id = sqlc.narg('trace_id')::text)
  ORDER BY n.trace_id, n.span_id, n.seq DESC
), candidates AS MATERIALIZED (
  SELECT DISTINCT trace_ref AS candidate_ref
  FROM latest_in_window l
  WHERE (sqlc.narg('service')::text IS NULL OR l.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR l.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR l.name ILIKE sqlc.narg('term')::text OR l.trace_id ILIKE sqlc.narg('term')::text
         OR l.span_id ILIKE sqlc.narg('term')::text)
), grouped AS MATERIALIZED (
  SELECT s.trace_ref AS trace_ref,
         min(s.trace_id)::text AS trace_id,
         min(s.started_at) AS first_started_at,
         max(s.ended_at) AS last_ended_at,
         max(s.received_at) AS last_received_at,
         (CASE WHEN max(s.ended_at) >= min(s.started_at)
               THEN (extract(epoch FROM (max(s.ended_at) - min(s.started_at))) * 1000)::float8 END) AS duration_ms,
         count(*)::int AS span_count,
         (count(*) FILTER (WHERE s.status = 'error'))::int AS error_count,
         (count(*) FILTER (WHERE s.parent_span_id IS NULL))::int AS root_count,
         coalesce((array_agg(DISTINCT s.service_name COLLATE "C" ORDER BY s.service_name COLLATE "C")
                   FILTER (WHERE s.service_name IS NOT NULL))[1:20], ARRAY[]::text[])::text[] AS service_names,
         (array_agg(DISTINCT s.name COLLATE "C" ORDER BY s.name COLLATE "C"))[1:20]::text[] AS span_names,
         (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1]::text AS name
  FROM candidates c
  CROSS JOIN LATERAL (
    SELECT DISTINCT ON (l.trace_id, l.span_id) l.trace_ref, l.trace_id, l.span_id, l.name, l.status, l.parent_span_id, l.service_name, l.started_at, l.ended_at, l.received_at
    FROM span l
    WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor_at AND l.trace_ref = c.candidate_ref
    ORDER BY l.trace_id, l.span_id, l.seq DESC
  ) s
  WHERE s.received_at >= @from_at AND s.received_at < @to_at
  GROUP BY s.trace_ref
), keyed AS (
  SELECT g.*,
         (CASE @field::text WHEN 'duration' THEN g.duration_ms WHEN 'spans' THEN g.span_count::float8
                            WHEN 'errors' THEN g.error_count::float8 END) AS sort_num,
         (CASE @field::text WHEN 'name' THEN lower(g.name) COLLATE "C"
                            WHEN 'service' THEN lower(g.service_names[1]) COLLATE "C" END) AS sort_txt
  FROM grouped g
)
SELECT k.trace_ref, k.trace_id, k.first_started_at, k.last_ended_at, k.last_received_at, k.duration_ms, k.span_count, k.error_count, k.root_count, k.service_names, k.span_names, k.name, k.sort_num, k.sort_txt, NULL AS beyond
FROM keyed k
WHERE (NOT @has_after::bool
   OR (@after_null::bool AND k.trace_ref > @after_ref::text AND (
         (@kind::text = 'ts' AND k.last_received_at IS NULL) OR (@kind::text = 'num' AND k.sort_num IS NULL)
         OR (@kind::text = 'txt' AND k.sort_txt IS NULL)))
   OR (NOT @after_null::bool AND (
         (@kind::text = 'ts' AND ((@ascending::bool AND k.last_received_at > (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond')) OR (NOT @ascending::bool AND k.last_received_at < (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond'))
             OR k.last_received_at = (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') AND k.trace_ref > @after_ref::text))
         OR (@kind::text = 'num' AND ((@ascending::bool AND k.sort_num > @after_num::float8) OR (NOT @ascending::bool AND k.sort_num < @after_num::float8)
             OR k.sort_num IS NULL OR (k.sort_num = @after_num::float8 AND k.trace_ref > @after_ref::text)))
         OR (@kind::text = 'txt' AND ((@ascending::bool AND k.sort_txt > @after_txt::text) OR (NOT @ascending::bool AND k.sort_txt < @after_txt::text)
             OR k.sort_txt IS NULL OR (k.sort_txt = @after_txt::text AND k.trace_ref > @after_ref::text))))))
ORDER BY CASE WHEN @kind::text = 'ts' AND @ascending::bool THEN k.last_received_at END ASC NULLS LAST,
         CASE WHEN @kind::text = 'ts' AND NOT @ascending::bool THEN k.last_received_at END DESC NULLS LAST,
         CASE WHEN @ascending::bool THEN k.sort_num END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_num END DESC NULLS LAST,
         CASE WHEN @ascending::bool THEN k.sort_txt END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_txt END DESC NULLS LAST,
         k.trace_ref ASC
LIMIT @page_limit::int;

-- name: WalkEdgeNewest :one
-- The time of the first row left out by a walk of skip rows of the received index from the newest end. No row
-- when the walk reaches the end of the range.
SELECT received_at FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND received_at >= @from_at AND received_at < @to_at
  AND (NOT @has_bound::bool OR received_at <= @bound_at)
ORDER BY received_at DESC NULLS LAST
OFFSET @skip::bigint LIMIT 1;

-- name: WalkEdgeOldest :one
-- The time of the first row left out by a walk of skip rows of the received index from the oldest end. No row
-- when the walk reaches the end of the range.
SELECT received_at FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND received_at >= @from_at AND received_at < @to_at
  AND (NOT @has_bound::bool OR received_at >= @bound_at)
ORDER BY received_at ASC NULLS LAST
OFFSET @skip::bigint LIMIT 1;

-- name: ListTracesWalked :many
-- The page of the received-time sorts without filters, from the traces met by a walk of the received index (the
-- candidates: received before the edge when newest, after it when oldest; every trace when there is no edge).
-- beyond says that the summary is past the edge, so no trace outside the walk can come before it.
WITH candidates AS MATERIALIZED (
  SELECT w.trace_ref AS candidate_ref FROM span w
  WHERE w.tenant_id = @tenant_id AND w.project_id = @project_id AND w.environment_id = @environment_id AND w.received_at >= @floor_at AND w.received_at >= @from_at AND w.received_at < @to_at
    AND (NOT @has_bound::bool OR (@newest::bool AND w.received_at <= @bound_at) OR (NOT @newest::bool AND w.received_at >= @bound_at))
    AND (NOT @has_edge::bool OR (@newest::bool AND w.received_at > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')) OR (NOT @newest::bool AND w.received_at < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')))
  GROUP BY w.trace_ref
), grouped AS MATERIALIZED (
  SELECT s.trace_ref AS trace_ref,
         min(s.trace_id)::text AS trace_id,
         min(s.started_at) AS first_started_at,
         max(s.ended_at) AS last_ended_at,
         max(s.received_at) AS last_received_at,
         (CASE WHEN max(s.ended_at) >= min(s.started_at)
               THEN (extract(epoch FROM (max(s.ended_at) - min(s.started_at))) * 1000)::float8 END) AS duration_ms,
         count(*)::int AS span_count,
         (count(*) FILTER (WHERE s.status = 'error'))::int AS error_count,
         (count(*) FILTER (WHERE s.parent_span_id IS NULL))::int AS root_count,
         coalesce((array_agg(DISTINCT s.service_name COLLATE "C" ORDER BY s.service_name COLLATE "C")
                   FILTER (WHERE s.service_name IS NOT NULL))[1:20], ARRAY[]::text[])::text[] AS service_names,
         (array_agg(DISTINCT s.name COLLATE "C" ORDER BY s.name COLLATE "C"))[1:20]::text[] AS span_names,
         (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1]::text AS name
  FROM candidates c
  CROSS JOIN LATERAL (
    SELECT DISTINCT ON (l.trace_id, l.span_id) l.trace_ref, l.trace_id, l.span_id, l.name, l.status, l.parent_span_id, l.service_name, l.started_at, l.ended_at, l.received_at
    FROM span l
    WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor_at AND l.trace_ref = c.candidate_ref
    ORDER BY l.trace_id, l.span_id, l.seq DESC
  ) s
  WHERE s.received_at >= @from_at AND s.received_at < @to_at
  GROUP BY s.trace_ref
)
SELECT g.trace_ref, g.trace_id, g.first_started_at, g.last_ended_at, g.last_received_at, g.duration_ms, g.span_count,
       g.error_count, g.root_count, g.service_names, g.span_names, g.name, NULL AS sort_num, NULL AS sort_txt,
       (CASE WHEN TRUE THEN (@has_edge::bool AND ((@newest::bool AND g.last_received_at > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')) OR (NOT @newest::bool AND g.last_received_at < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')))) END) AS beyond
FROM grouped g
WHERE (NOT @has_after::bool
   OR (@newest::bool AND (g.last_received_at < (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') OR (g.last_received_at = (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') AND g.trace_ref > @after_ref::text)))
   OR (NOT @newest::bool AND (g.last_received_at > (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') OR (g.last_received_at = (timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond') AND g.trace_ref > @after_ref::text))))
ORDER BY CASE WHEN @newest::bool THEN g.last_received_at END DESC NULLS LAST,
         CASE WHEN NOT @newest::bool THEN g.last_received_at END ASC NULLS LAST, g.trace_ref ASC
LIMIT @page_limit::int;

-- name: TextAnchorTrace :many
-- The text sort value of a trace over the latest versions of its spans in the window (no row when none is left).
SELECT (CASE WHEN @by_name::bool
             THEN lower((array_agg(t.name ORDER BY (t.parent_span_id IS NOT NULL), t.started_at NULLS LAST, t.name COLLATE "C"))[1]) COLLATE "C"
             ELSE lower(min(t.service_name COLLATE "C")) COLLATE "C" END) AS value
FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id) n.name, n.service_name, n.parent_span_id, n.started_at
  FROM span n
  WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at AND n.trace_ref = @trace_ref AND n.received_at >= @from_at AND n.received_at < @to_at
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) t
HAVING count(*) > 0;

-- name: TraceSummary :one
-- The summary of one trace over the latest version of each of its spans.
WITH s AS (
  SELECT DISTINCT ON (n.trace_id, n.span_id) n.trace_ref, n.trace_id, n.span_id, n.name, n.status, n.parent_span_id, n.service_name, n.started_at, n.ended_at, n.received_at
    FROM span n
    WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at AND n.trace_ref = @trace_ref
    ORDER BY n.trace_id, n.span_id, n.seq DESC
)
SELECT s.trace_ref AS trace_ref,
         min(s.trace_id)::text AS trace_id,
         min(s.started_at) AS first_started_at,
         max(s.ended_at) AS last_ended_at,
         max(s.received_at) AS last_received_at,
         (CASE WHEN max(s.ended_at) >= min(s.started_at)
               THEN (extract(epoch FROM (max(s.ended_at) - min(s.started_at))) * 1000)::float8 END) AS duration_ms,
         count(*)::int AS span_count,
         (count(*) FILTER (WHERE s.status = 'error'))::int AS error_count,
         (count(*) FILTER (WHERE s.parent_span_id IS NULL))::int AS root_count,
         coalesce((array_agg(DISTINCT s.service_name COLLATE "C" ORDER BY s.service_name COLLATE "C")
                   FILTER (WHERE s.service_name IS NOT NULL))[1:20], ARRAY[]::text[])::text[] AS service_names,
         (array_agg(DISTINCT s.name COLLATE "C" ORDER BY s.name COLLATE "C"))[1:20]::text[] AS span_names,
         (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1]::text AS name
FROM s
GROUP BY s.trace_ref;

-- name: TraceSpans :many
-- The latest version of the spans of a trace, by span id; one span only, or every span but it, when asked.
SELECT t.trace_ref, t.span_ref, t.trace_id, t.span_id, t.parent_span_id, t.name, t.kind, t.service_name, t.scope_name, t.scope_version, t.started_at, t.ended_at, t.received_at, t.duration_ms, t.status
FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id) n.*
  FROM span n
  WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at AND n.trace_ref = @trace_ref
    AND (NOT @only_span::bool OR n.span_ref = @span_ref::text)
    AND (NOT @without_span::bool OR n.span_ref <> @span_ref::text)
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) t
ORDER BY t.span_id ASC
LIMIT @max_rows::int;

-- name: SpanIdsOfTrace :many
-- The ids among the given ones that the trace has a span (of any version) for.
SELECT DISTINCT span_id FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND trace_ref = @trace_ref AND span_id = ANY(@span_ids::text[]);

-- name: LabelSpans :many
-- The latest version of every span of the traces, with the columns the per-trace labelling reads. Run it on a few
-- traces that are already narrowed, never on a window.
SELECT DISTINCT ON (trace_id, span_id) trace_id, span_id, parent_span_id, started_at, ended_at, status, conversation_key, end_user_ref, pipeline_ref, step_name, turn_kind, tool_kind, agent_name, agent_key, llm_operation, llm_model, llm_tokens_in, llm_tokens_out
FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND trace_id = ANY(@trace_ids::text[])
ORDER BY trace_id, span_id, seq DESC;

-- name: PipelineNames :many
-- The names of the pipelines named by the spans of a trace.
SELECT pipeline_ref::text AS pipeline_ref, min(pipeline_name)::text AS name FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND trace_id = @trace_id AND pipeline_ref IS NOT NULL AND pipeline_name IS NOT NULL
GROUP BY pipeline_ref;
