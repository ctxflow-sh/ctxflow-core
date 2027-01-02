-- +goose Up
-- +goose StatementBegin
-- A sign-in with the identity provider of an organization finds an account by (provider_id, account_id) and adds a
-- membership once: both pairs become unique. Duplicates in existing data stop the migration with the error of the
-- constraint that cannot be created; no row is deleted.
ALTER TABLE public.account ADD CONSTRAINT account_provider_account_uq UNIQUE (provider_id, account_id);
ALTER TABLE public.member ADD CONSTRAINT member_organization_user_uq UNIQUE (organization_id, user_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE public.member DROP CONSTRAINT member_organization_user_uq;
ALTER TABLE public.account DROP CONSTRAINT account_provider_account_uq;
-- +goose StatementEnd
