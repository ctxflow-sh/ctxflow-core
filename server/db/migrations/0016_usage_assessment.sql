CREATE TABLE "usage_assessment" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "usage_assessment_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"turn_id" bigint,
	"context_item_id" bigint,
	"turn_trace_id" text NOT NULL,
	"turn_span_ref" text,
	"item_ref" text NOT NULL,
	"scoring_method" text NOT NULL,
	"score" double precision,
	"threshold" double precision,
	"used" boolean NOT NULL,
	"complete" boolean,
	"source_trace_id" text NOT NULL,
	"source_span_ref" text NOT NULL,
	"source_started_at" timestamp with time zone NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL
);
--> statement-breakpoint
ALTER TABLE "context_item" ADD CONSTRAINT "context_item_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id");--> statement-breakpoint
ALTER TABLE "usage_assessment" ADD CONSTRAINT "usage_assessment_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "usage_assessment" ADD CONSTRAINT "usage_assessment_turn_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","turn_id") REFERENCES "public"."turn"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "usage_assessment" ADD CONSTRAINT "usage_assessment_context_item_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","context_item_id") REFERENCES "public"."context_item"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "usage_assessment_key_uq" ON "usage_assessment" USING btree ("tenant_id","project_id","environment_id","turn_trace_id","item_ref","scoring_method");--> statement-breakpoint
CREATE INDEX "usage_assessment_turn_idx" ON "usage_assessment" USING btree ("turn_id");--> statement-breakpoint
CREATE INDEX "usage_assessment_item_idx" ON "usage_assessment" USING btree ("context_item_id");--> statement-breakpoint
CREATE INDEX "usage_assessment_source_idx" ON "usage_assessment" USING btree ("tenant_id","project_id","environment_id","source_trace_id");--> statement-breakpoint
