ALTER TABLE "project" ADD COLUMN "kind" text DEFAULT 'standard' NOT NULL;--> statement-breakpoint
ALTER TABLE "project" ADD CONSTRAINT "project_kind_ck" CHECK ("project"."kind" in ('standard', 'demo'));--> statement-breakpoint
-- Marks the demo projects that exist: slug `demo-agent` and an ingest key named `demo-agent`, which
-- only the demo service creates. A project merely named "Demo agent" stays `standard`. The oldest
-- one of an organization wins, so the unique index below cannot fail. The migration runs as the table owner,
-- which has no `app.tenant_id`: `FORCE` is lifted on both tables for the update and set again after it, all in
-- the migration transaction.
ALTER TABLE "project" NO FORCE ROW LEVEL SECURITY;--> statement-breakpoint
ALTER TABLE "api_key" NO FORCE ROW LEVEL SECURITY;--> statement-breakpoint
UPDATE "project" SET "kind" = 'demo' WHERE "id" IN (
  SELECT DISTINCT ON ("p"."tenant_id") "p"."id"
  FROM "project" "p"
  WHERE "p"."slug" = 'demo-agent'
    AND EXISTS (
      SELECT 1 FROM "api_key" "k"
      WHERE "k"."tenant_id" = "p"."tenant_id" AND "k"."project_id" = "p"."id" AND "k"."name" = 'demo-agent'
    )
  ORDER BY "p"."tenant_id", "p"."created_at", "p"."id"
);--> statement-breakpoint
ALTER TABLE "project" FORCE ROW LEVEL SECURITY;--> statement-breakpoint
ALTER TABLE "api_key" FORCE ROW LEVEL SECURITY;--> statement-breakpoint
CREATE UNIQUE INDEX "project_tenant_demo_uq" ON "project" USING btree ("tenant_id") WHERE "project"."kind" = 'demo';
