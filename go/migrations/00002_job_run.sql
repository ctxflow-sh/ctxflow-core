-- +goose Up
-- +goose StatementBegin
-- Port of the drizzle migration 0104_job_run, plus the row of the span rebuild.
-- One row per background job that activity may start, seeded far in the past so the first activity runs each of them.
-- Not a tenant table: no row-level security. The default privileges of the baseline give the app role every DML right
-- on a new table; it only reads and updates this one (the claim), so insert and delete are taken away.
CREATE TABLE public.job_run (
    name text PRIMARY KEY NOT NULL,
    started_at timestamp with time zone NOT NULL
);

INSERT INTO public.job_run (name, started_at) VALUES
    ('text:sweep', 'epoch'),
    ('purge:sweep', 'epoch'),
    ('ledger:sweep', 'epoch'),
    ('auth:sweep', 'epoch'),
    ('span:rebuild', 'epoch');

REVOKE INSERT, DELETE ON public.job_run FROM ctxflow_app;
-- +goose StatementEnd

