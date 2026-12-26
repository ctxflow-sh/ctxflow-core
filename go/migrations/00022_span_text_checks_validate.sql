-- +goose Up
-- The checks 00020 added to span_text, validated in their own transaction: VALIDATE lets reads and writes go on.
ALTER TABLE public.span_text VALIDATE CONSTRAINT span_text_state_ck;
ALTER TABLE public.span_text VALIDATE CONSTRAINT span_text_content_hashes_ck;
