-- +goose Up
-- +goose StatementBegin
-- Single sign-on of an organization: one OpenID Connect connection, and the email domains the organization proved it
-- owns.
--
-- The client secret is stored sealed with the app secret (package secretbox); client_secret_last4 is all of it that is
-- ever shown.
CREATE TABLE public.sso_connection (
    tenant_id text NOT NULL,
    issuer text NOT NULL,
    client_id text NOT NULL,
    client_secret_sealed text NOT NULL,
    client_secret_last4 text DEFAULT ''::text NOT NULL,
    default_role text NOT NULL,
    enabled boolean NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT sso_connection_pkey PRIMARY KEY (tenant_id),
    CONSTRAINT sso_connection_default_role_ck CHECK ((default_role = ANY (ARRAY['member'::text, 'viewer'::text]))),
    CONSTRAINT sso_connection_organization_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE
);

ALTER TABLE ONLY public.sso_connection FORCE ROW LEVEL SECURITY;
ALTER TABLE public.sso_connection ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON public.sso_connection USING ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text))) WITH CHECK ((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)));

-- A global table, without row-level security: a sign-in finds the organization of a domain before it has a tenant.
-- Every query of the configuration filters by tenant_id. A domain may be pending in several organizations and verified
-- in at most one.
CREATE TABLE public.sso_domain (
    tenant_id text NOT NULL,
    domain text NOT NULL,
    verification_token text NOT NULL,
    verified_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT sso_domain_pkey PRIMARY KEY (tenant_id, domain),
    CONSTRAINT sso_domain_organization_fk FOREIGN KEY (tenant_id) REFERENCES public.organization(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX sso_domain_verified_uq ON public.sso_domain USING btree (domain) WHERE (verified_at IS NOT NULL);

GRANT SELECT, DELETE ON TABLE public.sso_connection, public.sso_domain TO ctxflow_purger;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- migration-check: allow destructive -- the down of single sign-on drops only what the up created
DROP TABLE public.sso_domain, public.sso_connection;
-- +goose StatementEnd
