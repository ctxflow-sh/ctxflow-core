-- +goose Up
-- The prompt a model call says it used (ctxflow.prompt.name and ctxflow.prompt.version): copies of attributes of the
-- ledger, filled by the span projection. Both are null when the call names no prompt; the version alone is null when
-- the application used its own fallback text.
ALTER TABLE public.span
    ADD COLUMN prompt_name text,
    ADD COLUMN prompt_version integer;
