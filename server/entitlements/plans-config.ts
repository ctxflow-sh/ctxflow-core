import { z } from "zod";
import { log } from "../log";

const limitsSchema = z.record(z.string(), z.number().int().nonnegative());
const planSchema = z.object({
  features: z.array(z.string()),
  limits: limitsSchema,
});

/**
 * Private Cloud plans (`CTXFLOW_PLANS_CONFIG`, JSON): the Free plan, and the plan, features and
 * limits that each billing price id stands for. The code holds no figures; this is where they live.
 */
const plansConfigSchema = z.object({
  free: planSchema,
  prices: z.record(z.string(), planSchema.extend({ plan: z.string().min(1) })),
});
export type PlansConfig = z.infer<typeof plansConfigSchema>;

/**
 * What a missing or invalid config gives: Free with no paid features. Limits cannot be invented, so
 * they are absent (no limit): the safe side is that no paid feature opens, not that Free users are blocked.
 */
const CLOSED: PlansConfig = { free: { features: [], limits: {} }, prices: {} };

let cached: { raw: string | undefined; config: PlansConfig } | undefined;

/**
 * The plans config of this process, parsed once per distinct value. An invalid value is logged as an
 * error (once) and fails closed to `CLOSED`.
 */
export function getPlansConfig(): PlansConfig {
  const raw = process.env.CTXFLOW_PLANS_CONFIG?.trim() || undefined;
  if (cached !== undefined && cached.raw === raw) return cached.config;
  let config = CLOSED;
  if (raw !== undefined) {
    try {
      config = plansConfigSchema.parse(JSON.parse(raw));
    } catch (error) {
      log.error(
        "CTXFLOW_PLANS_CONFIG is invalid: Cloud runs as Free",
        {},
        error,
      );
    }
  } else {
    log.warn("CTXFLOW_PLANS_CONFIG is not set: Cloud runs as Free");
  }
  cached = { raw, config };
  return config;
}
