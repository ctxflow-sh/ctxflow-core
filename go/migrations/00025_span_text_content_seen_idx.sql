-- +goose NO TRANSACTION
-- +goose Up
-- The contents by when they were last seen: the text sweep finds the old ones.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_text_content_seen_idx ON public.span_text_content USING btree (tenant_id, project_id, last_seen_at);
