-- +goose NO TRANSACTION
-- +goose Up
-- The parts of split values that have not expired, by age: the text sweep finds the ones past their retention.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_text_live_part_idx ON public.span_text USING btree (tenant_id, project_id, received_at) WHERE ((content_hash IS NOT NULL) AND (expired_at IS NULL));
