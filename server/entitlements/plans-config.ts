import { z } from "zod";
import { log } from "../log";

/**
 * Optional private config (`CTXFLOW_PLANS_CONFIG`, JSON) with the limits of the unlicensed `free`
 * plan. It only restricts: it never grants a feature. Without it `free` has no limits.
 */
const plansConfigSchema = z.object({
  free: z.object({
    limits: z.record(z.string(), z.number().int().nonnegative()),
  }),
});
export type PlansConfig = z.infer<typeof plansConfigSchema>;

type Loaded = { raw: string | undefined } & (
  { config: PlansConfig | null } | { failure: Error }
);
let cached: Loaded | undefined;

/** Parses the env value; a value that is set but invalid is a failure. */
function load(raw: string | undefined): Loaded {
  if (raw === undefined) return { raw, config: null };
  try {
    return { raw, config: plansConfigSchema.parse(JSON.parse(raw)) };
  } catch (error) {
    return {
      raw,
      failure: new Error("CTXFLOW_PLANS_CONFIG is set but invalid", {
        cause: error,
      }),
    };
  }
}

/**
 * The plans config of this process, parsed once per distinct value; null when it is not set. A value
 * that is set but invalid throws (logged once): on Node the core does not start
 * (`server/plugins/plans-config.ts`), on Workers every request fails with 500
 * (`server/middleware/license-env.ts`). In dev it is logged once and then treated as absent.
 */
export function getPlansConfig(): PlansConfig | null {
  const raw = process.env.CTXFLOW_PLANS_CONFIG?.trim() || undefined;
  if (cached === undefined || cached.raw !== raw) {
    cached = load(raw);
    if ("failure" in cached) {
      log.error(cached.failure.message, {}, cached.failure.cause);
    }
  }
  if ("failure" in cached) {
    if (import.meta.dev) return null;
    throw cached.failure;
  }
  return cached.config;
}
