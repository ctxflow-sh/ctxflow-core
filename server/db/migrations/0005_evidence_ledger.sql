CREATE TABLE "evidence_chain_head" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"seq" bigint NOT NULL,
	"hash" text,
	CONSTRAINT "evidence_chain_head_tenant_id_project_id_environment_id_pk" PRIMARY KEY("tenant_id","project_id","environment_id")
);
--> statement-breakpoint
CREATE TABLE "evidence_event" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "evidence_event_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"seq" bigint NOT NULL,
	"kind" text NOT NULL,
	"received_at" timestamp with time zone DEFAULT now() NOT NULL,
	"event_time" timestamp with time zone,
	"trace_id" text,
	"span_id" text,
	"content_hash" text NOT NULL,
	"payload" jsonb NOT NULL,
	"hash" text NOT NULL,
	"prev_hash" text
);
--> statement-breakpoint
ALTER TABLE "evidence_chain_head" ADD CONSTRAINT "evidence_chain_head_tenant_project_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "evidence_event" ADD CONSTRAINT "evidence_event_tenant_project_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "evidence_event_chain_seq_uq" ON "evidence_event" USING btree ("tenant_id","project_id","environment_id","seq");--> statement-breakpoint
CREATE UNIQUE INDEX "evidence_event_content_uq" ON "evidence_event" USING btree ("tenant_id","project_id","environment_id","kind","content_hash") WHERE "evidence_event"."kind" <> 'span';--> statement-breakpoint
CREATE INDEX "evidence_event_trace_idx" ON "evidence_event" USING btree ("tenant_id","project_id","trace_id");