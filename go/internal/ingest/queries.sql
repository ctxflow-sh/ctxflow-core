-- name: SumMonthSpans :one
-- Spans of an organization ingested in a UTC month (sum of its environment counters).
SELECT coalesce(sum(spans), 0)::bigint AS total
FROM usage_counter
WHERE tenant_id = @tenant_id AND month >= to_date(@month_start::text, 'YYYY-MM-DD') AND month < to_date(@next_month::text, 'YYYY-MM-DD');

-- name: LockIgnoredAttributes :one
-- The stored ignored attributes of an environment, locked: concurrent writers of several processes queue on the row.
SELECT ignored_attributes FROM environment WHERE tenant_id = @tenant_id AND id = @environment_id FOR UPDATE;

-- name: SetIgnoredAttributes :exec
UPDATE environment SET ignored_attributes = @ignored_attributes::jsonb WHERE tenant_id = @tenant_id AND id = @environment_id;
