-- Partial covering indexes for the whole-window reads of actions and app calls. Drizzle cannot declare
-- INCLUDE, so the covering columns are written here (the schema declares the key columns and the predicate).
-- Tool spans of a window; covers tool_name, trace_id.
CREATE INDEX "span_tool_received_idx" ON "span" USING btree ("tenant_id","project_id","environment_id","received_at") INCLUDE ("tool_name","trace_id") WHERE "span"."tool_kind" is not null;--> statement-breakpoint
-- Operation spans of a window (app calls and record writes); covers id, trace_id, span_id, seq, app_protocol.
CREATE INDEX "span_operation_received_idx" ON "span" USING btree ("tenant_id","project_id","environment_id","received_at") INCLUDE ("id","trace_id","span_id","seq","app_protocol") WHERE "span"."app_protocol" is not null or "span"."obs_kind" = 'record_write';
