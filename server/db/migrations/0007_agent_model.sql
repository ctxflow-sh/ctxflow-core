CREATE TYPE "public"."confidence" AS ENUM('verified', 'declared', 'observed', 'unresolved');--> statement-breakpoint
CREATE TYPE "public"."entity_kind" AS ENUM('agent', 'principal', 'conversation', 'environment_signal');--> statement-breakpoint
CREATE TYPE "public"."signal_kind" AS ENUM('S1', 'S2', 'S3', 'S4', 'S5', 'S6', 'S7', 'S8', 'S9', 'S10', 'S11');--> statement-breakpoint
CREATE TABLE "agent" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "agent_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"service_name" text NOT NULL,
	"name" text,
	"runtime" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"first_seq" bigint NOT NULL,
	"last_seq" bigint NOT NULL,
	"evidence_count" bigint NOT NULL,
	CONSTRAINT "agent_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "context_item" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "context_item_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"tool_call_id" bigint NOT NULL,
	"rank" integer NOT NULL,
	"kind" text NOT NULL,
	"item_ref" text NOT NULL,
	"score" double precision,
	"declared_c1" jsonb,
	"content_hash" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL
);
--> statement-breakpoint
CREATE TABLE "conversation" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "conversation_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"conversation_key" text NOT NULL,
	"agent_id" bigint,
	"principal_id" bigint,
	"first_seen" timestamp with time zone NOT NULL,
	"last_seen" timestamp with time zone NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"first_seq" bigint NOT NULL,
	"last_seq" bigint NOT NULL,
	"evidence_count" bigint NOT NULL,
	CONSTRAINT "conversation_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "environment_signal" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "environment_signal_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"signal" "signal_kind" NOT NULL,
	"first_seen" timestamp with time zone NOT NULL,
	"last_seen" timestamp with time zone NOT NULL,
	"coverage" double precision,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"first_seq" bigint NOT NULL,
	"last_seq" bigint NOT NULL,
	"evidence_count" bigint NOT NULL
);
--> statement-breakpoint
CREATE TABLE "evidence_link" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"entity_kind" "entity_kind" NOT NULL,
	"entity_id" bigint NOT NULL,
	"seq" bigint NOT NULL,
	CONSTRAINT "evidence_link_pk" PRIMARY KEY("tenant_id","project_id","environment_id","entity_kind","entity_id","seq")
);
--> statement-breakpoint
CREATE TABLE "normalize_cursor" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"last_seq" bigint DEFAULT 0 NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	"attempts" integer DEFAULT 0 NOT NULL,
	"last_error" text,
	"failed_at" timestamp with time zone,
	"retry_at" timestamp with time zone,
	CONSTRAINT "normalize_cursor_tenant_id_project_id_environment_id_pk" PRIMARY KEY("tenant_id","project_id","environment_id")
);
--> statement-breakpoint
CREATE TABLE "normalize_skipped" (
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"seq" bigint NOT NULL,
	"error_code" text NOT NULL,
	"adapter_version" text NOT NULL,
	"skipped_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "normalize_skipped_pk" PRIMARY KEY("tenant_id","project_id","environment_id","seq")
);
--> statement-breakpoint
CREATE TABLE "principal" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "principal_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"user_ref" text NOT NULL,
	"kind" text DEFAULT 'human' NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"first_seq" bigint NOT NULL,
	"last_seq" bigint NOT NULL,
	"evidence_count" bigint NOT NULL,
	CONSTRAINT "principal_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "tool_call" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "tool_call_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"turn_id" bigint NOT NULL,
	"tool_name" text NOT NULL,
	"side" text NOT NULL,
	"span_ref" text NOT NULL,
	"status" text,
	"pair_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "tool_call_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
CREATE TABLE "turn" (
	"id" bigint PRIMARY KEY GENERATED ALWAYS AS IDENTITY (sequence name "turn_id_seq" INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START WITH 1 CACHE 1),
	"tenant_id" text NOT NULL,
	"project_id" text NOT NULL,
	"environment_id" text NOT NULL,
	"conversation_id" bigint,
	"agent_id" bigint,
	"seq" integer,
	"trace_id" text NOT NULL,
	"root_span_id" text NOT NULL,
	"started_at" timestamp with time zone,
	"ended_at" timestamp with time zone,
	"tokens_in" bigint,
	"tokens_out" bigint,
	"status" text,
	"closed" boolean DEFAULT false NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"confidence" "confidence" NOT NULL,
	"method" text NOT NULL,
	"adapter" text NOT NULL,
	"adapter_version" text NOT NULL,
	"evidence_ids" bigint[] DEFAULT '{}'::bigint[] NOT NULL,
	CONSTRAINT "turn_chain_id_uq" UNIQUE("tenant_id","project_id","environment_id","id")
);
--> statement-breakpoint
ALTER TABLE "agent" ADD CONSTRAINT "agent_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "context_item" ADD CONSTRAINT "context_item_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "context_item" ADD CONSTRAINT "context_item_tool_call_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","tool_call_id") REFERENCES "public"."tool_call"("tenant_id","project_id","environment_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "conversation" ADD CONSTRAINT "conversation_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "conversation" ADD CONSTRAINT "conversation_agent_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","agent_id") REFERENCES "public"."agent"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "conversation" ADD CONSTRAINT "conversation_principal_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","principal_id") REFERENCES "public"."principal"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "environment_signal" ADD CONSTRAINT "environment_signal_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "evidence_link" ADD CONSTRAINT "evidence_link_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "normalize_cursor" ADD CONSTRAINT "normalize_cursor_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "normalize_skipped" ADD CONSTRAINT "normalize_skipped_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "principal" ADD CONSTRAINT "principal_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "tool_call" ADD CONSTRAINT "tool_call_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "tool_call" ADD CONSTRAINT "tool_call_turn_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","turn_id") REFERENCES "public"."turn"("tenant_id","project_id","environment_id","id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "turn" ADD CONSTRAINT "turn_environment_fk" FOREIGN KEY ("tenant_id","project_id","environment_id") REFERENCES "public"."environment"("tenant_id","project_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "turn" ADD CONSTRAINT "turn_conversation_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","conversation_id") REFERENCES "public"."conversation"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "turn" ADD CONSTRAINT "turn_agent_fk" FOREIGN KEY ("tenant_id","project_id","environment_id","agent_id") REFERENCES "public"."agent"("tenant_id","project_id","environment_id","id") ON DELETE no action ON UPDATE no action;--> statement-breakpoint
CREATE UNIQUE INDEX "agent_key_uq" ON "agent" USING btree ("tenant_id","project_id","environment_id","service_name");--> statement-breakpoint
CREATE UNIQUE INDEX "context_item_key_uq" ON "context_item" USING btree ("tool_call_id","rank");--> statement-breakpoint
CREATE UNIQUE INDEX "conversation_key_uq" ON "conversation" USING btree ("tenant_id","project_id","environment_id","conversation_key");--> statement-breakpoint
CREATE UNIQUE INDEX "environment_signal_key_uq" ON "environment_signal" USING btree ("tenant_id","project_id","environment_id","signal");--> statement-breakpoint
CREATE UNIQUE INDEX "principal_key_uq" ON "principal" USING btree ("tenant_id","project_id","environment_id","user_ref");--> statement-breakpoint
CREATE UNIQUE INDEX "tool_call_key_uq" ON "tool_call" USING btree ("turn_id","span_ref");--> statement-breakpoint
CREATE UNIQUE INDEX "turn_key_uq" ON "turn" USING btree ("tenant_id","project_id","environment_id","trace_id","root_span_id");--> statement-breakpoint
CREATE INDEX "turn_conversation_idx" ON "turn" USING btree ("conversation_id","seq");