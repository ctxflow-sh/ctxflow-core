import { defineConfig } from "drizzle-kit";

export default defineConfig({
  dialect: "postgresql",
  schema: "./server/db/schema",
  out: "./server/db/migrations",
  dbCredentials: {
    url:
      process.env.DATABASE_MIGRATION_URL ??
      "postgres://ctxflow:ctxflow@localhost:5432/ctxflow",
  },
});
