-- +goose NO TRANSACTION
-- +goose Up
-- The newest turn start of an environment (health lastTurnAt) is one backward probe of this index: activity spans in
-- the order of their start. The predicate is the one of span_activity_received_idx, so the planner matches both.
CREATE INDEX CONCURRENTLY IF NOT EXISTS span_activity_started_idx ON public.span USING btree (tenant_id, project_id, environment_id, started_at DESC) WHERE ((turn_kind = 'agent'::text) OR (llm_operation IS NOT NULL) OR (tool_name IS NOT NULL) OR (tool_kind IS NOT NULL));
