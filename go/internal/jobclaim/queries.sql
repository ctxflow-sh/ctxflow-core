-- name: ClaimDue :many
-- Claims the jobs whose last start is older than their interval: one atomic statement that sets started_at to now and
-- returns the names it claimed. Two requests that race for the same job cannot both claim it: the second sees the new
-- started_at once the first commits. The table has no row-level security, so this runs in an unscoped transaction.
UPDATE job_run AS j
SET started_at = now()
FROM unnest(@names::text[]) WITH ORDINALITY AS due(name, pos)
WHERE j.name = due.name AND j.started_at < now() - make_interval(secs => (@interval_seconds::float8[])[due.pos::int])
RETURNING j.name;

-- name: ListNames :many
-- The jobs that have a row: a registered job without one is never claimed.
SELECT name FROM job_run ORDER BY name;
