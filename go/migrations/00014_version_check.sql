-- +goose Up
-- +goose StatementBegin
-- The daily version check: one row with the random id the instance sends, when the next request may go and the last
-- valid answer. An instance table: no tenant, no row-level security. The default privileges of the baseline give the
-- app role SELECT, INSERT, UPDATE and DELETE. The first check creates the row; deleting it makes a new id.
CREATE TABLE public.version_check (
    singleton       boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    ping_id         text NOT NULL,
    next_check_at   timestamptz NOT NULL,
    checked_at      timestamptz,
    checked_version text,
    answer          jsonb
);

INSERT INTO public.job_run (name, started_at) VALUES ('version:check', 'epoch');
-- +goose StatementEnd
