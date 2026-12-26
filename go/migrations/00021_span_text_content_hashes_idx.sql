-- +goose NO TRANSACTION
-- +goose Up
-- The rows of an environment that use a content, by any of their hashes. With btree_gin (00020) the environment is a
-- column of the GIN index, so a search for a common hash does not read the rows of other environments.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_text_content_hashes_idx ON public.span_text USING gin (environment_id, content_hashes) WHERE (content_hashes IS NOT NULL);
