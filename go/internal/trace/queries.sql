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
SELECT c.trace_ref, c.span_ref, c.trace_id, c.span_id, c.parent_span_id, c.name, c.kind, c.service_name, c.scope_name, c.scope_version, c.started_at, c.ended_at, c.received_at, c.duration_ms, c.status, c.seq, NULL AS sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = c.tenant_id AND later.project_id = c.project_id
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
SELECT c.trace_ref, c.span_ref, c.trace_id, c.span_id, c.parent_span_id, c.name, c.kind, c.service_name, c.scope_name, c.scope_version, c.started_at, c.ended_at, c.received_at, c.duration_ms, c.status, c.seq, NULL AS sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = c.tenant_id AND later.project_id = c.project_id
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
SELECT k.trace_ref, k.span_ref, k.trace_id, k.span_id, k.parent_span_id, k.name, k.kind, k.service_name, k.scope_name, k.scope_version, k.started_at, k.ended_at, k.received_at, k.duration_ms, k.status, k.seq, k.sort_num, NULL AS sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = k.tenant_id AND later.project_id = k.project_id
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
SELECT k.trace_ref, k.span_ref, k.trace_id, k.span_id, k.parent_span_id, k.name, k.kind, k.service_name, k.scope_name, k.scope_version, k.started_at, k.ended_at, k.received_at, k.duration_ms, k.status, k.seq, NULL AS sort_num, k.sort_txt, EXISTS (SELECT 1 FROM span later WHERE later.tenant_id = k.tenant_id AND later.project_id = k.project_id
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

-- name: ListTraces :many
-- One page of trace summaries over the latest version of each span received in the window, in two phases.
-- Phase 1 names candidate traces, a superset of the answer: source 'walk' takes the traces with a span received
-- before the edge of a walk of the received index (every trace when there is no edge); source 'index' takes the
-- traces with a span row matching the filters (served by the service, status and received indexes); source 'scored'
-- takes the matching spans of the few traces a selective score filter gave (span_identity_idx).
-- Phase 2 takes the latest version of each candidate's spans, re-checks the exact filter (a trace stays when a span
-- at its latest receipt in the window matches), computes the sort keys, applies the scope, the cursor and the page,
-- and summarizes only the traces of the page.
-- kind: ts (the received time), num or txt; field: the sort field (received, duration, spans, errors, name, service).
-- scope_limit > 0 sorts only the newest scope_limit traces: by the latest receipt over the traces a walk settled
-- (those past its edge), or by the latest receipt of a span that matches the filters (source 'index' with an edge: only
-- the newest scope_limit + 1 traces that pass the exact filter are summarized). Without an edge it covers every candidate. scope_total is the number of traces the scope chose from
-- (more than scope_limit means the sort was limited).
-- beyond says that the summary is past the edge of the walk, so no trace outside the walk can come before it.
WITH raw AS MATERIALIZED (
  SELECT w.trace_ref AS candidate_ref, NULL::timestamptz AS match_at FROM span w
  WHERE @source::text = 'walk' AND w.tenant_id = @tenant_id AND w.project_id = @project_id AND w.environment_id = @environment_id AND w.received_at >= @floor_at
    AND w.received_at >= @from_at AND w.received_at < @to_at
    AND (NOT @has_bound::bool OR (@walk_newest::bool AND w.received_at <= @bound_at) OR (NOT @walk_newest::bool AND w.received_at >= @bound_at))
    AND (NOT @has_edge::bool OR (@walk_newest::bool AND w.received_at > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')) OR (NOT @walk_newest::bool AND w.received_at < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')))
  GROUP BY w.trace_ref
  UNION
  SELECT n.trace_ref AS candidate_ref, max(n.received_at) AS match_at FROM span n
  WHERE @source::text = 'index' AND n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id AND n.received_at >= @floor_at
    AND n.received_at >= @from_at AND n.received_at < @to_at
    AND (NOT @has_edge::bool OR (@walk_newest::bool AND n.received_at > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')) OR (NOT @walk_newest::bool AND n.received_at < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')))
    AND (sqlc.narg('trace_id')::text IS NULL OR n.trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('service')::text IS NULL OR n.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR n.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR n.name ILIKE sqlc.narg('term')::text OR n.trace_id ILIKE sqlc.narg('term')::text
         OR n.span_id ILIKE sqlc.narg('term')::text)
  GROUP BY n.trace_ref
  UNION
  SELECT m.trace_ref AS candidate_ref, max(m.received_at) AS match_at FROM span m
  WHERE @source::text = 'scored' AND m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
    AND m.trace_id = ANY(@scored_traces::text[])
    AND m.received_at >= @floor_at AND m.received_at >= @from_at AND m.received_at < @to_at
    AND (sqlc.narg('service')::text IS NULL OR m.service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR m.status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR m.name ILIKE sqlc.narg('term')::text OR m.trace_id ILIKE sqlc.narg('term')::text
         OR m.span_id ILIKE sqlc.narg('term')::text)
  GROUP BY m.trace_ref
), candidates AS MATERIALIZED (
  SELECT r.candidate_ref, r.match_at FROM raw r
  -- The score filter is a semi-join from each candidate: the trace id of its ref, then the current scores of that trace.
  WHERE (sqlc.narg('score_field')::text IS NULL OR EXISTS (
       SELECT 1 FROM score sc
       WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
         AND sc.config_id = sqlc.narg('score_field')::text AND sc.superseded_at IS NULL
         AND sc.trace_id = (SELECT t.trace_id FROM span t
              WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
                AND t.trace_ref = r.candidate_ref LIMIT 1)
         AND (sqlc.narg('score_source')::text IS NULL OR sc.source = sqlc.narg('score_source')::text)
         AND (sqlc.narg('score_min')::float8 IS NULL OR sc.value_num >= sqlc.narg('score_min')::float8)
         AND (sqlc.narg('score_max')::float8 IS NULL OR sc.value_num <= sqlc.narg('score_max')::float8)
         AND NOT EXISTS (
             SELECT 1 FROM end_user_erasure_trace e
             WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
               AND e.trace_id = sc.trace_id)))
    AND ((sqlc.narg('service')::text IS NULL AND sqlc.narg('status')::text IS NULL AND sqlc.narg('term')::text IS NULL)
     OR EXISTS (
       SELECT 1 FROM (
         SELECT DISTINCT ON (l.trace_id, l.span_id) l.trace_id, l.span_id, l.name, l.status, l.service_name
         FROM span l
         WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor_at
           AND l.trace_ref = r.candidate_ref AND l.received_at >= @from_at AND l.received_at < @to_at
         ORDER BY l.trace_id, l.span_id, l.seq DESC
       ) x
       WHERE (sqlc.narg('service')::text IS NULL OR x.service_name = sqlc.narg('service')::text)
         AND (sqlc.narg('status')::text IS NULL OR x.status = sqlc.narg('status')::text)
         AND (sqlc.narg('term')::text IS NULL OR x.name ILIKE sqlc.narg('term')::text OR x.trace_id ILIKE sqlc.narg('term')::text
              OR x.span_id ILIKE sqlc.narg('term')::text)))
), chosen AS MATERIALIZED (
  SELECT c.candidate_ref, c.match_at FROM candidates c
  ORDER BY c.match_at DESC NULLS LAST, c.candidate_ref
  LIMIT NULLIF(@chosen_limit::int, 0)
), lean AS MATERIALIZED (
  SELECT s.trace_ref AS trace_ref,
         max(s.received_at) AS last_received_at,
         (CASE WHEN max(s.ended_at) >= min(s.started_at)
               THEN (extract(epoch FROM (max(s.ended_at) - min(s.started_at))) * 1000)::float8 END) AS duration_ms,
         count(*)::int AS span_count,
         (count(*) FILTER (WHERE s.status = 'error'))::int AS error_count,
         (CASE WHEN @field::text = 'name'
               THEN (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1] END)::text AS name,
         min(s.service_name COLLATE "C") AS first_service,
         max(c.match_at) AS match_at
  FROM chosen c
  CROSS JOIN LATERAL (
    SELECT DISTINCT ON (l.trace_id, l.span_id) l.trace_ref, l.trace_id, l.span_id, l.name, l.status, l.parent_span_id, l.service_name, l.started_at, l.ended_at, l.received_at
    FROM span l
    WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor_at AND l.trace_ref = c.candidate_ref
    ORDER BY l.trace_id, l.span_id, l.seq DESC
  ) s
  WHERE s.received_at >= @from_at AND s.received_at < @to_at
  GROUP BY s.trace_ref
), scoped AS (
  SELECT g.trace_ref, g.last_received_at, g.duration_ms, g.span_count, g.error_count, g.name, g.first_service,
         (row_number() OVER (ORDER BY coalesce(g.match_at, g.last_received_at) DESC NULLS LAST, g.trace_ref))::int AS scope_rank,
         (count(*) OVER ())::int AS scope_total
  FROM lean g
  WHERE @scope_limit::int = 0 OR NOT @has_edge::bool OR @source::text <> 'walk'
     OR (@walk_newest::bool AND g.last_received_at > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond'))
     OR (NOT @walk_newest::bool AND g.last_received_at < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond'))
), keyed AS (
  SELECT g.*,
         (CASE @field::text WHEN 'duration' THEN g.duration_ms WHEN 'spans' THEN g.span_count::float8
                            WHEN 'errors' THEN g.error_count::float8 END) AS sort_num,
         (CASE @field::text WHEN 'name' THEN lower(g.name) COLLATE "C"
                            WHEN 'service' THEN lower(g.first_service) COLLATE "C" END) AS sort_txt
  FROM scoped g
  WHERE @scope_limit::int = 0 OR g.scope_rank <= @scope_limit::int
), page AS (
  SELECT k.trace_ref, k.last_received_at, k.sort_num, k.sort_txt, k.scope_total,
         (row_number() OVER (ORDER BY CASE WHEN @kind::text = 'ts' AND @ascending::bool THEN k.last_received_at END ASC NULLS LAST,
                                    CASE WHEN @kind::text = 'ts' AND NOT @ascending::bool THEN k.last_received_at END DESC NULLS LAST,
                                    CASE WHEN @ascending::bool THEN k.sort_num END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_num END DESC NULLS LAST,
                                    CASE WHEN @ascending::bool THEN k.sort_txt END ASC NULLS LAST, CASE WHEN NOT @ascending::bool THEN k.sort_txt END DESC NULLS LAST,
                                    k.trace_ref ASC))::int AS pos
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
  ORDER BY pos
  LIMIT @page_limit::int
), summary AS (
SELECT p.trace_ref AS trace_ref, p.pos AS pos,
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
       (array_agg(s.name ORDER BY (s.parent_span_id IS NOT NULL), s.started_at NULLS LAST, s.name COLLATE "C"))[1]::text AS name,
       p.sort_num AS sort_num, p.sort_txt AS sort_txt,
       (CASE WHEN TRUE THEN (@has_edge::bool AND ((@walk_newest::bool AND max(s.received_at) > (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')) OR (NOT @walk_newest::bool AND max(s.received_at) < (timestamptz 'epoch' + (@edge_us::bigint) * interval '1 microsecond')))) END) AS beyond,
       p.scope_total AS scope_total
FROM page p
CROSS JOIN LATERAL (
  SELECT DISTINCT ON (l.trace_id, l.span_id) l.trace_ref, l.trace_id, l.span_id, l.name, l.status, l.parent_span_id, l.service_name, l.started_at, l.ended_at, l.received_at
  FROM span l
  WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor_at AND l.trace_ref = p.trace_ref
  ORDER BY l.trace_id, l.span_id, l.seq DESC
) s
WHERE s.received_at >= @from_at AND s.received_at < @to_at
GROUP BY p.trace_ref, p.pos, p.sort_num, p.sort_txt, p.scope_total
)
SELECT m.trace_ref, m.trace_id, m.first_started_at, m.last_ended_at, m.last_received_at, m.duration_ms, m.span_count, m.error_count, m.root_count, m.service_names, m.span_names, m.name, m.sort_num, m.sort_txt, m.beyond, m.scope_total
FROM summary m
ORDER BY m.pos;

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

-- name: MatchedWalk :one
-- A walk of the first walk_rows rows that match the filters, from the newest end of the received index: the time of the
-- last row read (the edge; no row when the range holds fewer rows) and the traces with a row received after it. The order
-- is plain DESC (received_at is never null) so that the service and status indexes can serve it backward.
WITH w AS (
  SELECT trace_ref, received_at FROM span
  WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @floor_at AND received_at >= @from_at AND received_at < @to_at
    AND (sqlc.narg('trace_id')::text IS NULL OR trace_id = sqlc.narg('trace_id')::text)
    AND (sqlc.narg('service')::text IS NULL OR service_name = sqlc.narg('service')::text)
    AND (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text)
    AND (sqlc.narg('term')::text IS NULL OR name ILIKE sqlc.narg('term')::text OR trace_id ILIKE sqlc.narg('term')::text
         OR span_id ILIKE sqlc.narg('term')::text)
  ORDER BY received_at DESC
  LIMIT @walk_rows::bigint
)
SELECT (CASE WHEN count(*) >= @walk_rows::bigint THEN min(received_at) END) AS edge_at,
       (count(DISTINCT trace_ref) FILTER (WHERE received_at > (SELECT min(x.received_at) FROM w x)))::int AS traces
FROM w;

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
SELECT t.trace_ref, t.span_ref, t.trace_id, t.span_id, t.parent_span_id, t.name, t.kind, t.service_name, t.scope_name, t.scope_version, t.started_at, t.ended_at, t.received_at, t.duration_ms, t.status, t.seq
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
