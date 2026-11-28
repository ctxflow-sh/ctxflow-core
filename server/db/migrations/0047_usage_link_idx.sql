-- M14b T2: the normalizer looks up the ctxflow.usage spans that name a turn by their first span link
-- (an SDK or collector verdict wins over the usage the core computes). Expand only: no code before
-- this needs the index.
CREATE INDEX "evidence_event_usage_link_idx" ON "evidence_event" USING btree ("tenant_id","project_id","environment_id",("payload" -> 'span' -> 'links' -> 0 ->> 'traceId')) WHERE "evidence_event"."kind" = 'span' and "evidence_event"."payload" -> 'span' ->> 'name' = 'ctxflow.usage';