-- +goose NO TRANSACTION
-- +goose Up
-- The ledger viewer opens an event by its chain hash: one probe of this index per lookup, inside one environment.
CREATE INDEX CONCURRENTLY IF NOT EXISTS evidence_event_hash_idx ON public.evidence_event USING btree (tenant_id, project_id, environment_id, hash);
