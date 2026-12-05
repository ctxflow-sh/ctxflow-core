// Applies the drizzle migrations as the owner role. Same effect as `pnpm db:migrate` (drizzle-kit), without a checkout:
// the production image bundles this file with drizzle-orm and runs it as `migrate`.
// Usage: CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:...@host/ctxflow node scripts/db-migrate.ts [migrations-dir]
import { drizzle } from "drizzle-orm/postgres-js";
import { migrate } from "drizzle-orm/postgres-js/migrator";
import postgres from "postgres";

const url = process.env.CTXFLOW_DATABASE_MIGRATION_URL;
if (!url) {
  console.error(
    "migrate: CTXFLOW_DATABASE_MIGRATION_URL is not set (owner role URL).",
  );
  process.exit(1);
}
const folder = process.argv[2] ?? "server/db/migrations";

const client = postgres(url, { max: 1, onnotice: () => undefined });
try {
  await migrate(drizzle(client), { migrationsFolder: folder });
  console.log("migrate: migrations applied.");
} catch (error) {
  // drizzle wraps the driver error: the useful message is in `cause`.
  const cause = error instanceof Error ? error.cause : undefined;
  console.error(
    "migrate:",
    error instanceof Error ? error.message : String(error),
    cause instanceof Error ? `\n  caused by: ${cause.message}` : "",
  );
  process.exitCode = 1;
} finally {
  await client.end();
}
