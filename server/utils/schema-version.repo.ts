import { sql } from "drizzle-orm";
import { useDb } from "./db";
import { innermostCode } from "./db-errors";

/** Postgres codes of a bookkeeping table the app role cannot see: no privilege, no table, no schema. */
const UNREADABLE_CODES = new Set(["42501", "42P01", "3F000"]);

/**
 * `created_at` (the journal `when`) of the newest migration in `drizzle.__drizzle_migrations`, read as
 * the app role. Null when no migration is readable: the table is empty, missing, or the role has no
 * privilege on it (a database that has not run the latest migrations). Other errors (connection...)
 * are thrown.
 */
export async function latestAppliedMigration(): Promise<number | null> {
  try {
    const [row] = await useDb().execute<{ latest: number | null }>(
      sql`select max(created_at)::float8 as latest from drizzle.__drizzle_migrations`,
    );
    return row?.latest ?? null;
  } catch (error) {
    const code = innermostCode(error);
    if (code !== undefined && UNREADABLE_CODES.has(code)) return null;
    throw error;
  }
}
