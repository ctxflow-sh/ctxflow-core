-- +goose Up
-- +goose StatementBegin
-- The drizzle migrations 0102_project_kind and 0103_schema_version_grant, which came after the 0.6.0 state that the
-- baseline holds. Written by hand; `go run ./cmd/baseline check` proves that a database adopted at the baseline and
-- migrated by this file has the same schema as one the drizzle migrator built.

ALTER TABLE "project" ADD COLUMN "kind" text DEFAULT 'standard' NOT NULL;
ALTER TABLE "project" ADD CONSTRAINT "project_kind_ck" CHECK ("project"."kind" in ('standard', 'demo'));

-- Marks the demo projects that exist: slug `demo-agent` and an ingest key named `demo-agent`, which
-- only the demo service creates. A project merely named "Demo agent" stays `standard`. The oldest
-- one of an organization wins, so the unique index below cannot fail. The migration runs as the table owner,
-- which has no `app.tenant_id`: `FORCE` is lifted on both tables for the update and set again after it, all in
-- the migration transaction.
ALTER TABLE "project" NO FORCE ROW LEVEL SECURITY;
ALTER TABLE "api_key" NO FORCE ROW LEVEL SECURITY;
UPDATE "project" SET "kind" = 'demo' WHERE "id" IN (
  SELECT DISTINCT ON ("p"."tenant_id") "p"."id"
  FROM "project" "p"
  WHERE "p"."slug" = 'demo-agent'
    AND EXISTS (
      SELECT 1 FROM "api_key" "k"
      WHERE "k"."tenant_id" = "p"."tenant_id" AND "k"."project_id" = "p"."id" AND "k"."name" = 'demo-agent'
    )
  ORDER BY "p"."tenant_id", "p"."created_at", "p"."id"
);
ALTER TABLE "project" FORCE ROW LEVEL SECURITY;
ALTER TABLE "api_key" FORCE ROW LEVEL SECURITY;
CREATE UNIQUE INDEX "project_tenant_demo_uq" ON "project" USING btree ("tenant_id") WHERE "project"."kind" = 'demo';

-- The TypeScript server reads the newest applied migration from `drizzle.__drizzle_migrations` at start. That table
-- exists only on a database that drizzle migrated; a database that goose created has no `drizzle` schema.
DO $$
BEGIN
  IF to_regclass('drizzle.__drizzle_migrations') IS NOT NULL THEN
    GRANT USAGE ON SCHEMA "drizzle" TO ctxflow_app;
    GRANT SELECT ON "drizzle"."__drizzle_migrations" TO ctxflow_app;
  END IF;
END $$;
-- +goose StatementEnd
