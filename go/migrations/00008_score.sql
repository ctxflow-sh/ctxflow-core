-- +goose Up
-- +goose StatementBegin
-- Scores: the fields a project scores its traces on (score_config) and the scores given (score).
--
-- A score points to a whole trace (span_id ''), a span, one item of a span (item_ref), or a whole conversation
-- (conversation_ref, the public ref of the span table; then there is no trace_id). It has no foreign key to the span
-- table: a score may arrive before its trace, and the span rows are rebuilt from the ledger. A change keeps the old row,
-- marked superseded, so there is one current row per target, field, source and author. A field is for one kind of
-- target (applies_to), which never changes.

-- One field of a project. An archived field is removed from the project: its name stays taken and its scores stay.
CREATE TABLE public.score_config (
    id text NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    name text NOT NULL,
    value_type text NOT NULL,
    applies_to text DEFAULT 'answer'::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    position integer NOT NULL,
    annotatable boolean DEFAULT true NOT NULL,
    created_by text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    archived_at timestamp with time zone,
    CONSTRAINT score_config_pkey PRIMARY KEY (id),
    CONSTRAINT score_config_name_uq UNIQUE (tenant_id, project_id, name),
    CONSTRAINT score_config_tenant_project_id_uq UNIQUE (tenant_id, project_id, id),
    CONSTRAINT score_config_value_type_ck CHECK ((value_type = ANY (ARRAY['number'::text, 'like'::text, 'text'::text]))),
    CONSTRAINT score_config_applies_to_ck CHECK ((applies_to = ANY (ARRAY['answer'::text, 'conversation'::text]))),
    CONSTRAINT score_config_project_fk FOREIGN KEY (tenant_id, project_id) REFERENCES public.project(tenant_id, id) ON DELETE CASCADE
);

-- value_num holds the number and like values (like is 1, dislike is 0), value_text the text values. A text value whose
-- retention ended leaves both null and text_expired_at set. evaluator_run_id names the run that made a judge score.
CREATE TABLE public.score (
    id uuid NOT NULL,
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    environment_id text NOT NULL,
    config_id text NOT NULL,
    trace_id text,
    conversation_ref text,
    span_id text DEFAULT ''::text NOT NULL,
    item_ref text DEFAULT ''::text NOT NULL,
    value_num double precision,
    value_text text,
    source text NOT NULL,
    author_key text NOT NULL,
    evaluator_run_id text,
    comment text,
    text_expired_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    superseded_at timestamp with time zone,
    CONSTRAINT score_pkey PRIMARY KEY (id),
    CONSTRAINT score_value_num_ck CHECK (((value_num IS NULL) OR ((value_num >= (0)::double precision) AND (value_num <= (1)::double precision)))),
    CONSTRAINT score_value_ck CHECK (((num_nonnulls(value_num, value_text) = 1) OR ((num_nonnulls(value_num, value_text) = 0) AND (text_expired_at IS NOT NULL)))),
    CONSTRAINT score_item_ck CHECK (((item_ref = ''::text) OR (span_id <> ''::text))),
    CONSTRAINT score_target_ck CHECK ((num_nonnulls(trace_id, conversation_ref) = 1)),
    CONSTRAINT score_conversation_ck CHECK (((conversation_ref IS NULL) OR ((span_id = ''::text) AND (item_ref = ''::text)))),
    CONSTRAINT score_source_ck CHECK ((source = ANY (ARRAY['api'::text, 'judge'::text, 'human'::text, 'end_user'::text]))),
    CONSTRAINT score_environment_fk FOREIGN KEY (tenant_id, project_id, environment_id) REFERENCES public.environment(tenant_id, project_id, id) ON DELETE CASCADE,
    CONSTRAINT score_config_fk FOREIGN KEY (tenant_id, project_id, config_id) REFERENCES public.score_config(tenant_id, project_id, id) ON DELETE CASCADE
);

-- One current score per target, field, source and author.
CREATE UNIQUE INDEX score_current_uq ON public.score USING btree (tenant_id, project_id, environment_id, trace_id, span_id, item_ref, config_id, source, author_key) WHERE (superseded_at IS NULL);

-- One current score per conversation, field, source and author (nulls are not distinct, so the current rows collide on
-- superseded_at), and every version of the scores of a conversation.
CREATE UNIQUE INDEX score_conversation_uq ON public.score USING btree (tenant_id, project_id, environment_id, conversation_ref, config_id, source, author_key, superseded_at) NULLS NOT DISTINCT WHERE (conversation_ref IS NOT NULL);

-- The current scores of one field over time.
CREATE INDEX score_config_created_idx ON public.score USING btree (tenant_id, project_id, environment_id, config_id, created_at) INCLUDE (value_num, source, trace_id) WHERE (superseded_at IS NULL);

-- Every version of the scores of a trace, the replaced ones included: what goes with the trace.
CREATE INDEX score_trace_idx ON public.score USING btree (tenant_id, project_id, environment_id, trace_id, created_at);

-- The free text a project still stores, oldest first.
CREATE INDEX score_text_created_idx ON public.score USING btree (tenant_id, project_id, created_at) WHERE ((comment IS NOT NULL) OR (value_text IS NOT NULL));

ALTER TABLE ONLY public.score_config FORCE ROW LEVEL SECURITY;
ALTER TABLE public.score_config ENABLE ROW LEVEL SECURITY;
ALTER TABLE ONLY public.score FORCE ROW LEVEL SECURITY;
ALTER TABLE public.score ENABLE ROW LEVEL SECURITY;

CREATE POLICY tenant_project_isolation ON public.score_config USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

CREATE POLICY tenant_project_isolation ON public.score USING (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text)))) WITH CHECK (((tenant_id = NULLIF(current_setting('app.tenant_id'::text, true), ''::text)) AND (project_id = NULLIF(current_setting('app.project_id'::text, true), ''::text))));

GRANT SELECT, DELETE ON TABLE public.score_config TO ctxflow_purger;
GRANT SELECT, DELETE ON TABLE public.score TO ctxflow_purger;

-- The default fields of the projects that already exist, deleted ones in their grace period included. The owner role is
-- subject to the row policies of project, so the rows are written as the purger role, which bypasses them. The list is
-- frozen here; the server has its own copy for new projects.
GRANT INSERT ON TABLE public.score_config TO ctxflow_purger;

SET LOCAL ROLE ctxflow_purger;

INSERT INTO public.score_config (id, tenant_id, project_id, name, value_type, applies_to, description, position)
SELECT gen_random_uuid()::text, p.tenant_id, p.id, d.name, d.value_type, d.applies_to, d.description, d.position
FROM public.project p
CROSS JOIN (VALUES
    ('rating', 'like', 'answer', 'Was the answer good?', 0),
    ('correctness', 'number', 'answer', 'Is the answer true?', 1),
    ('groundedness', 'number', 'answer', 'Does the context support the answer?', 2),
    ('notes', 'text', 'answer', 'Anything the team should know', 3),
    ('resolved', 'like', 'conversation', 'Did the conversation solve what the user asked for?', 4)
) AS d(name, value_type, applies_to, description, position);

RESET ROLE;

REVOKE INSERT ON TABLE public.score_config FROM ctxflow_purger;
-- +goose StatementEnd
