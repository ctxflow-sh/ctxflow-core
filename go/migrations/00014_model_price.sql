-- +goose Up
-- +goose StatementBegin
-- The model prices of a project: what the customer pays for the tokens of a model, in USD per 1M tokens, from a date on.
-- The cost of a call is computed when it is read, so no amount is stored.
--
-- provider is '' for a price of any provider; valid_from is NULL for a price that is valid since ever.
CREATE TABLE public.model_price (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    provider text DEFAULT ''::text NOT NULL,
    model text NOT NULL,
    valid_from timestamp with time zone,
    input_usd numeric(14,6) NOT NULL,
    output_usd numeric(14,6) NOT NULL,
    cache_read_usd numeric(14,6),
    cache_write_usd numeric(14,6),
    created_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT model_price_pkey PRIMARY KEY (id),
    CONSTRAINT model_price_uq UNIQUE NULLS NOT DISTINCT (tenant_id, project_id, provider, model, valid_from),
    CONSTRAINT model_price_amounts_ck CHECK (((input_usd >= (0)::numeric) AND (output_usd >= (0)::numeric) AND (cache_read_usd >= (0)::numeric) AND (cache_write_usd >= (0)::numeric))),
    CONSTRAINT model_price_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE ONLY public.model_price FORCE ROW LEVEL SECURITY;
ALTER TABLE public.model_price ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_project_isolation ON public.model_price USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

GRANT SELECT, DELETE ON TABLE public.model_price TO ctxflow_purger;
-- +goose StatementEnd
