-- +goose NO TRANSACTION
-- +goose Up
-- The rows that use a content, by any of their hashes.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_text_content_hashes_idx ON public.span_text USING gin (content_hashes) WHERE (content_hashes IS NOT NULL);
