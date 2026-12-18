import { and, or, lt, eq, sql } from "drizzle-orm";
import { jobRun } from "../db/schema";
import { useDb } from "../utils/db";
import type { SweepName } from "./jobs.rules";

/**
 * Claims the tasks of `due` whose last start is older than their interval: one atomic statement that
 * sets `started_at` to now and returns the names it claimed. Two requests that race for the same task
 * cannot both claim it (the second sees the new `started_at` once the first commits). Not a tenant
 * table: it runs on the plain connection.
 */
export async function claimDue(
  tasks: ReadonlyArray<{ name: SweepName; intervalSeconds: number }>,
): Promise<string[]> {
  if (tasks.length === 0) return [];
  const claimed = await useDb()
    .update(jobRun)
    .set({ startedAt: sql`now()` })
    .where(
      or(
        ...tasks.map((t) =>
          and(
            eq(jobRun.name, t.name),
            lt(
              jobRun.startedAt,
              sql`now() - make_interval(secs => ${t.intervalSeconds})`,
            ),
          ),
        ),
      ),
    )
    .returning({ name: jobRun.name });
  return claimed.map((row) => row.name);
}
