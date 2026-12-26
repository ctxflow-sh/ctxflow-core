-- +goose NO TRANSACTION
-- +goose Up
-- The rows that point to a content, by its hash.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_text_content_hash_idx ON public.span_text USING btree (tenant_id, project_id, environment_id, content_hash) WHERE (content_hash IS NOT NULL);
