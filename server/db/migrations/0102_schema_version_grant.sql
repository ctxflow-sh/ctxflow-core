-- The server reads the newest applied migration from `drizzle.__drizzle_migrations` at start to check
-- that the schema matches its build. The app role gets read access to that one table, nothing else.
-- The migrator creates the schema and the table before it runs a migration, so this also works on a
-- fresh database.
GRANT USAGE ON SCHEMA "drizzle" TO ctxflow_app;
--> statement-breakpoint
GRANT SELECT ON "drizzle"."__drizzle_migrations" TO ctxflow_app;
