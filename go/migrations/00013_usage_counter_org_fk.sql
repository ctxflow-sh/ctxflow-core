-- +goose Up
-- +goose StatementBegin
-- The month usage of an organization must outlive its environments and projects: the counter hangs from the
-- organization, not from the environment. project_id and environment_id stay as plain columns (the primary key
-- is unchanged). Deleting the organization still removes its usage.
ALTER TABLE public.usage_counter DROP CONSTRAINT usage_counter_environment_fk;
ALTER TABLE public.usage_counter
    ADD CONSTRAINT usage_counter_tenant_id_organization_id_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE;
-- +goose StatementEnd
