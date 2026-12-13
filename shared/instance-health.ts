/** Shapes of what `GET /api/health` and `GET /api/health/ingest` report. One definition for the contract and the server. */
import { z } from "zod";

/** The report of `GET /api/health` when the database is unreachable. */
export const degradedSchema = z.object({
  status: z.literal("degraded"),
  db: z.literal("unreachable"),
  semconv: z.string(),
});

/** Result of the ingest check: ages and booleans only, never tenant data (`checkIngest`). */
export const ingestHealthSchema = z.object({
  /** `off`: check disabled; `empty`: nothing ingested yet; `fresh`; `stale`. */
  status: z.enum(["off", "empty", "fresh", "stale"]),
  stale: z.boolean(),
  /** Seconds since the newest ingested event of the deployment, null when there is none. */
  ageSeconds: z.number().int().nonnegative().nullable(),
  /** The configured threshold in hours, null when the check is off. */
  staleAfterHours: z.number().positive().nullable(),
});

export type IngestHealth = z.infer<typeof ingestHealthSchema>;
