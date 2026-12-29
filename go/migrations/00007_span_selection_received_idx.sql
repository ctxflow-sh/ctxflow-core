-- +goose NO TRANSACTION
-- +goose Up
-- The selection steps of an environment in a time window.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_selection_received_idx ON public.span USING btree (tenant_id, project_id, environment_id, received_at) WHERE (tool_kind IN ('rerank', 'select'));
