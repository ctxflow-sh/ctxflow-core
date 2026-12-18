-- name: SumMonthSpans :one
-- Spans an organization ingested in a UTC month: the sum of its environment counters.
SELECT coalesce(sum(spans), 0)::bigint AS total
FROM usage_counter
WHERE tenant_id = @tenant_id
  AND month >= to_date(@month_start::text, 'YYYY-MM-DD')
  AND month < to_date(@next_month_start::text, 'YYYY-MM-DD');

-- name: CountSpans :exec
-- Adds spans to the month counter of an environment. Call it inside the append transaction, after the head row is
-- locked: the counter row is per environment, so the chain lock already serializes its writers.
INSERT INTO usage_counter (tenant_id, project_id, environment_id, month, spans)
VALUES (@tenant_id, @project_id, @environment_id, to_date(@month::text, 'YYYY-MM-DD'), @spans::bigint)
ON CONFLICT (tenant_id, project_id, environment_id, month)
DO UPDATE SET spans = usage_counter.spans + excluded.spans;

-- name: UsedOnDay :one
-- Units of a per-day limit already used by an organization on a UTC day (0 when none).
SELECT coalesce(max(used), 0)::bigint AS used
FROM limit_counter
WHERE tenant_id = @tenant_id AND name = @name AND period = to_date(@period::text, 'YYYY-MM-DD');

-- name: TakeDailyUnit :execrows
-- Takes one unit of a per-day limit in one conditional upsert, so concurrent callers cannot pass the limit together.
-- No row is written, and 0 rows come back, when the day's units are used up.
INSERT INTO limit_counter (tenant_id, name, period, used)
VALUES (@tenant_id, @name, to_date(@period::text, 'YYYY-MM-DD'), 1)
ON CONFLICT (tenant_id, name, period)
DO UPDATE SET used = limit_counter.used + 1
WHERE limit_counter.used < @max_units::bigint;

-- name: SerializeByLimit :exec
-- Takes a transaction-scoped advisory lock keyed by organization and limit name, held until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));
