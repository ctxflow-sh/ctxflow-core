import type { IngestHealth } from "#shared/instance-health";
import { sql } from "drizzle-orm";
import { useDb } from "./db";

const STALE_ENV = "CTXFLOW_INGEST_STALE_HOURS";
const SECONDS_PER_HOUR = 3600;

/**
 * Threshold of `CTXFLOW_INGEST_STALE_HOURS` in hours, `undefined` when unset (check off).
 * Throws on a value that is not a positive number, so a typo fails at boot instead of silently
 * turning the check off.
 */
export function ingestStaleHours(
  env: NodeJS.ProcessEnv = process.env,
): number | undefined {
  const raw = env[STALE_ENV]?.trim();
  if (raw === undefined || raw === "") return undefined;
  const hours = Number(raw);
  if (!Number.isFinite(hours) || hours <= 0) {
    throw new Error(`${STALE_ENV} must be a positive number of hours`);
  }
  return hours;
}

/**
 * Compares the newest ledger event of the whole deployment (`ctxflow_last_ingest`, migration
 * 0037) with the threshold, using the database clock. One primary-key lookup.
 */
export async function checkIngest(
  hours: number | undefined,
): Promise<IngestHealth> {
  if (hours === undefined) {
    return {
      status: "off",
      stale: false,
      ageSeconds: null,
      staleAfterHours: null,
    };
  }
  const [row] = await useDb().execute<{ age: number | null }>(
    sql`select extract(epoch from (now() - ctxflow_last_ingest()))::float8 as age`,
  );
  const age = row?.age ?? null;
  if (age === null) {
    return {
      status: "empty",
      stale: false,
      ageSeconds: null,
      staleAfterHours: hours,
    };
  }
  const stale = age > hours * SECONDS_PER_HOUR;
  return {
    status: stale ? "stale" : "fresh",
    stale,
    ageSeconds: Math.max(0, Math.round(age)),
    staleAfterHours: hours,
  };
}
