-- +goose Up
-- For the index of the content hashes (00021). A trusted extension: CREATE on the database is enough.
CREATE EXTENSION IF NOT EXISTS btree_gin WITH SCHEMA public;
-- The content of the stored texts, once per environment: a message of a list and a long text are kept here, and the rows
-- of span_text point to them by the sha256 of their canonical form. The value is the bytes of the first one received.
CREATE TABLE public.span_text_content (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    hash bytea NOT NULL,
    value text NOT NULL,
    bytes integer NOT NULL,
    first_received_at timestamp with time zone DEFAULT now() NOT NULL,
    last_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT span_text_content_pkey PRIMARY KEY (tenant_id, project_id, environment_id, hash),
    CONSTRAINT span_text_content_hash_ck CHECK ((octet_length(hash) = 32)),
    CONSTRAINT span_text_content_bytes_ck CHECK ((bytes >= 0)),
    CONSTRAINT span_text_content_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id)
        REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE
);

ALTER TABLE ONLY public.span_text_content FORCE ROW LEVEL SECURITY;
ALTER TABLE public.span_text_content ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_project_isolation ON public.span_text_content USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));
GRANT SELECT, INSERT, DELETE, UPDATE ON TABLE public.span_text_content TO ctxflow_app;
GRANT SELECT, DELETE ON TABLE public.span_text_content TO ctxflow_purger;

-- A split value has no value of its own: the hashes of its contents, in order. A list of messages has one per message;
-- the object that wraps such a list adds one for the bytes before the first message and one for those after the last;
-- any other long text has one, the whole of it. The checks are added NOT VALID, so that no scan runs under the exclusive
-- lock of this change; 00022 validates them.
ALTER TABLE public.span_text
    ADD COLUMN content_hashes bytea[],
    DROP CONSTRAINT span_text_state_ck,
    ADD CONSTRAINT span_text_state_ck CHECK (((value IS NOT NULL) OR (expired_at IS NOT NULL) OR truncated OR (content_hashes IS NOT NULL))) NOT VALID,
    ADD CONSTRAINT span_text_content_hashes_ck CHECK (((content_hashes IS NULL) OR ((value IS NULL) AND (cardinality(content_hashes) > 0)))) NOT VALID;
