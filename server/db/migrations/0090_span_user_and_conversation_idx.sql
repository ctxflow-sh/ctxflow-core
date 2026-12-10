CREATE INDEX "span_end_user_received_idx" ON "span" USING btree ("tenant_id","project_id","environment_id","end_user_ref","received_at") WHERE "span"."end_user_ref" is not null;--> statement-breakpoint
-- Drizzle cannot declare INCLUDE: the conversation index also covers ended_at, so the conversation
-- list in "active" mode is an index-only scan.
DROP INDEX "span_conversation_idx";--> statement-breakpoint
CREATE INDEX "span_conversation_idx" ON "span" USING btree ("tenant_id","project_id","environment_id","conversation_key","started_at") INCLUDE ("trace_id","ended_at") WHERE "span"."conversation_key" is not null;
