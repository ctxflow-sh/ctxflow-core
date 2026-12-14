import { sql } from "drizzle-orm";
import { useDb } from "../utils/db";

/** Round trip to the database; rejects when it cannot be reached. */
export async function pingDb(): Promise<void> {
  await useDb().execute(sql`select 1`);
}
