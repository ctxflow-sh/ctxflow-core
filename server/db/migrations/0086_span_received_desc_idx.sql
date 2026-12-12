CREATE INDEX "span_received_desc_idx" ON "span" USING btree ("tenant_id","project_id","environment_id","received_at" DESC NULLS LAST,"span_ref");
