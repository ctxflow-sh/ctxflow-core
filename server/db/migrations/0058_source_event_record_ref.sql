-- A `record` source event stores the data source and the record id it names (6-2 review): `source_id` is
-- `<source>/<id>` and both parts may hold a `/`, so the pair cannot be told apart by splitting it. Rows
-- written before this get the split at the last `/` as a stop-gap; the replay of the chain (new `ctxflow`
-- adapter version) deletes and rewrites them with the declared pair. App traffic (calls with no turn) gets
-- a partial index on the window scan.
ALTER TABLE "source_event" ADD COLUMN "data_source" text;--> statement-breakpoint
ALTER TABLE "source_event" ADD COLUMN "record_id" text;--> statement-breakpoint
UPDATE "source_event" SET "data_source" = regexp_replace("source_id", '/[^/]*$', ''), "record_id" = substring("source_id" from '[^/]*$') WHERE "kind" = 'record';--> statement-breakpoint
CREATE INDEX "call_operation_app_idx" ON "call_operation" USING btree ("tenant_id","project_id","environment_id","started_at") WHERE "call_operation"."turn_id" is null;
