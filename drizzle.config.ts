import { defineConfig } from "drizzle-kit";

/** Owner role URL for drizzle-kit (`.env` is loaded by drizzle-kit); no silent localhost default. */
function migrationUrl(): string {
  const url = process.env.CTXFLOW_DATABASE_MIGRATION_URL?.trim();
  if (url) return url;
  throw new Error(
    process.env.DATABASE_MIGRATION_URL
      ? "DATABASE_MIGRATION_URL was renamed to CTXFLOW_DATABASE_MIGRATION_URL: rename it in your environment"
      : "CTXFLOW_DATABASE_MIGRATION_URL is not set (owner role URL, see .env.example)",
  );
}

export default defineConfig({
  dialect: "postgresql",
  schema: "./server/db/schema",
  out: "./server/db/migrations",
  // A getter: tools that only load this file (knip) do not need the variable.
  dbCredentials: {
    get url() {
      return migrationUrl();
    },
  },
});
