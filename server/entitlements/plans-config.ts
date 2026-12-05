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

type Loaded = { raw: string | undefined } & (
  { config: PlansConfig } | { failure: Error }
);
let cached: Loaded | undefined;

/** Parses the env value; throws a clear error when it is absent or invalid. */
function load(raw: string | undefined): Loaded {
  if (raw === undefined) {
    return {
      raw,
      failure: new Error(
        "CTXFLOW_PLANS_CONFIG is not set, and this deployment holds a cloud license",
      ),
    };
  }
  try {
    return { raw, config: plansConfigSchema.parse(JSON.parse(raw)) };
  } catch (error) {
    const failure = new Error(
      "CTXFLOW_PLANS_CONFIG is invalid, and this deployment holds a cloud license",
      { cause: error },
    );
    return { raw, failure };
  }
}

/**
 * The plans config of this process, parsed once per distinct value. Only a cloud deployment calls
 * it. A missing or invalid value throws (logged once): Cloud must never serve Free with no limits,
 * so the request fails with 500 and, on Node, the core does not start (`server/plugins/plans-config.ts`).
 */
export function getPlansConfig(): PlansConfig {
  const raw = process.env.CTXFLOW_PLANS_CONFIG?.trim() || undefined;
  if (cached === undefined || cached.raw !== raw) {
    cached = load(raw);
    if ("failure" in cached) {
      log.error(cached.failure.message, {}, cached.failure.cause);
    }
  }
  if ("failure" in cached) throw cached.failure;
  return cached.config;
}
