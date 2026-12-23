-- +goose Up
-- +goose StatementBegin
-- The model connections of a project: a provider and the API key of the customer, which ctxflow calls a model with.
--
-- The key is stored sealed with the app secret (package secretbox); secret_last4 is all of it that is ever shown.
-- Both are empty for a compatible server that asks for no key. base_url is set for a compatible server only.
CREATE TABLE public.llm_connection (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL,
    provider text NOT NULL,
    base_url text DEFAULT ''::text NOT NULL,
    secret_sealed text DEFAULT ''::text NOT NULL,
    secret_last4 text DEFAULT ''::text NOT NULL,
    created_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_used_at timestamp with time zone,
    CONSTRAINT llm_connection_pkey PRIMARY KEY (id),
    CONSTRAINT llm_connection_name_uq UNIQUE (tenant_id, project_id, name),
    CONSTRAINT llm_connection_tenant_project_id_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT llm_connection_provider_ck CHECK ((provider = ANY (ARRAY['openai'::text, 'anthropic'::text, 'openai_compatible'::text, 'anthropic_compatible'::text]))),
    CONSTRAINT llm_connection_base_url_ck CHECK (((provider = ANY (ARRAY['openai_compatible'::text, 'anthropic_compatible'::text])) = (base_url <> ''::text))),
    CONSTRAINT llm_connection_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE ONLY public.llm_connection FORCE ROW LEVEL SECURITY;
ALTER TABLE public.llm_connection ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_project_isolation ON public.llm_connection USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

GRANT SELECT, DELETE ON TABLE public.llm_connection TO ctxflow_purger;
-- +goose StatementEnd
