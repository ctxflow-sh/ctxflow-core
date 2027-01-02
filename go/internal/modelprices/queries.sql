-- name: ListPrices :many
-- The prices of a project, by model, provider and start date (the one valid since ever first).
SELECT id, provider, model, valid_from, input_usd::text AS input_usd, output_usd::text AS output_usd,
  cache_read_usd, cache_write_usd, created_at, updated_at
FROM model_price
WHERE tenant_id = @tenant_id AND project_id = @project_id
ORDER BY model, provider, valid_from NULLS FIRST;

-- name: LockPrices :exec
-- Serializes, until the transaction ends, the writers that add a price to the project.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountPrices :one
SELECT count(*) FROM model_price WHERE tenant_id = @tenant_id AND project_id = @project_id;

-- name: InsertPrice :one
-- A provider, model and start date the project already has is a unique violation.
INSERT INTO model_price (id, tenant_id, project_id, provider, model, valid_from, input_usd, output_usd, cache_read_usd,
  cache_write_usd, created_by)
VALUES (@id, @tenant_id, @project_id, @provider, @model, sqlc.narg('valid_from'), sqlc.arg('input_usd')::text::numeric,
  sqlc.arg('output_usd')::text::numeric, sqlc.narg('cache_read_usd'), sqlc.narg('cache_write_usd'), sqlc.narg('created_by'))
RETURNING id, provider, model, valid_from, input_usd::text AS input_usd, output_usd::text AS output_usd,
  cache_read_usd, cache_write_usd, created_at, updated_at;

-- name: UpdatePrice :one
UPDATE model_price
SET provider = @provider, model = @model, valid_from = sqlc.narg('valid_from'),
  input_usd = sqlc.arg('input_usd')::text::numeric, output_usd = sqlc.arg('output_usd')::text::numeric,
  cache_read_usd = sqlc.narg('cache_read_usd'), cache_write_usd = sqlc.narg('cache_write_usd'), updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING id, provider, model, valid_from, input_usd::text AS input_usd, output_usd::text AS output_usd,
  cache_read_usd, cache_write_usd, created_at, updated_at;

-- name: DeletePrice :execrows
DELETE FROM model_price WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: GetPrice :one
SELECT id, provider, model, valid_from, input_usd::text AS input_usd, output_usd::text AS output_usd,
  cache_read_usd, cache_write_usd, created_at, updated_at
FROM model_price
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
FOR UPDATE;
