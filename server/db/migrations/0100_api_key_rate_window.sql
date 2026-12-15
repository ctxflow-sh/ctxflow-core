ALTER TABLE "apikey" ADD COLUMN "rate_window_start" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "apikey" ADD COLUMN "rate_prev_count" integer DEFAULT 0 NOT NULL;