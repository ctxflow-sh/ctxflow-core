import { z } from "zod";

/**
 * Stable names of the limits. The code carries names, never figures: the value
 * of each comes from runtime configuration and no value means no limit.
 */
export type LimitName =
  /** Spans an organization may ingest per UTC month before the quota warning. */
  | "spans.per_month"
  /** Multiplier of `spans.per_month` at which ingest answers 429 (hard cap). */
  | "spans.hard_cap_factor"
  /** Manual project exports an organization may start per UTC day. */
  | "export.per_day"
  /** Members plus pending invitations an organization may hold. */
  | "members.max"
  /** Projects an organization may hold, with those in their grace period after a delete. */
  | "projects.max"
  /** Most days a ledger retention may be set to. */
  | "retention.max_days";

/** Response of `GET /api/usage`: the month's span usage of the organization against its limits. */
export const usageSchema = z.object({
  /** Month of the counter, `YYYY-MM` (UTC). */
  month: z.string().regex(/^\d{4}-\d{2}$/),
  spans: z.number().int().nonnegative(),
  /** `spans.per_month`; null when unset. */
  quota: z.number().int().positive().nullable(),
  /** `spans.per_month` x `spans.hard_cap_factor`; null when either is unset. */
  hardCap: z.number().int().positive().nullable(),
  /** Start of the next UTC month: when the counter resets. */
  resetsAt: z.iso.datetime(),
  /** Exports of today (UTC) against `export.per_day`; `limit` is null when unset. */
  exports: z.object({
    used: z.number().int().nonnegative(),
    limit: z.number().int().positive().nullable(),
    /** Start of the next UTC day: when the count resets. */
    resetsAt: z.iso.datetime(),
  }),
});

export type Usage = z.infer<typeof usageSchema>;

/** A usage with a quota set: the volume banner has nothing to show without one. */
export type QuotaUsage = Usage & { quota: number };

/** Start of the UTC month of `at`. */
export function utcMonthStart(at: Date): Date {
  return new Date(Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), 1));
}

/** Start of the UTC month after `at`. */
export function nextUtcMonthStart(at: Date): Date {
  return new Date(Date.UTC(at.getUTCFullYear(), at.getUTCMonth() + 1, 1));
}

/** Start of the next UTC day after `at`. */
export function nextUtcDayStart(at: Date): Date {
  return new Date(
    Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate() + 1),
  );
}

/** Whole seconds from `now` to `until`, at least 1: the value of a `Retry-After` header. */
export function retryAfterSeconds(now: Date, until: Date): number {
  return Math.max(1, Math.ceil((until.getTime() - now.getTime()) / 1000));
}
