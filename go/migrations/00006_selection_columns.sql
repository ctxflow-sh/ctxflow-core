-- +goose Up
-- A selection step (a rerank or a select tool call) keeps some of the items it received. The items it left out are rows
-- of span_document with dropped set; every reader of delivered items leaves them out.
ALTER TABLE public.span_document ADD COLUMN dropped boolean DEFAULT false NOT NULL;
ALTER TABLE public.span
    ADD COLUMN selection_name text,
    ADD COLUMN selection_reason text,
    ADD COLUMN selection_received integer,
    ADD COLUMN step_source_modified_at timestamp with time zone;
