-- Activation and renewal of the license: the last failed call to the license server (retry gate), the
-- clock skew it reported, and when the cert was last received (the renewal clock).
ALTER TABLE "instance" ADD COLUMN "last_attempt_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "instance" ADD COLUMN "clock_skew_seconds" integer;--> statement-breakpoint
ALTER TABLE "instance_license" ADD COLUMN "last_renewed_at" timestamp with time zone;