ALTER TABLE "environment_signal" ADD COLUMN "coverage_num" bigint;--> statement-breakpoint
ALTER TABLE "environment_signal" ADD COLUMN "coverage_den" bigint;--> statement-breakpoint
ALTER TABLE "environment_signal" DROP COLUMN "coverage";--> statement-breakpoint
ALTER TABLE "environment_signal" ADD CONSTRAINT "environment_signal_coverage_ck" CHECK (("environment_signal"."coverage_num" is null and "environment_signal"."coverage_den" is null) or ("environment_signal"."coverage_num" >= 0 and "environment_signal"."coverage_num" <= "environment_signal"."coverage_den"));