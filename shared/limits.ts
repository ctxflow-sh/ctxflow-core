import { z } from "zod";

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
