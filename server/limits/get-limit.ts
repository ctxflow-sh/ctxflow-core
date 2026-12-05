import type { LimitName } from "#shared/limits";

/** `runtimeConfig.limits` key, env var (`NUXT_LIMITS_*`) and accepted values of each limit. */
const CONFIG: Record<
  LimitName,
  { key: string; env: string; integer: boolean; min: number; rule: string }
> = {
  "spans.per_month": {
    key: "spansPerMonth",
    env: "NUXT_LIMITS_SPANS_PER_MONTH",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
  "spans.hard_cap_factor": {
    key: "spansHardCapFactor",
    env: "NUXT_LIMITS_SPANS_HARD_CAP_FACTOR",
    integer: false,
    min: 1,
    rule: "a number of at least 1",
  },
  "export.per_day": {
    key: "exportPerDay",
    env: "NUXT_LIMITS_EXPORT_PER_DAY",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
};

/** The limit names, to validate them all. */
export const LIMIT_NAMES = Object.keys(CONFIG) as LimitName[];

/**
 * Value of a named limit from runtime configuration, or null when unset or empty (no value means
 * no limit). The code holds no figures (ADR-022 point 10). A value that is set and invalid throws,
 * unless `onInvalid` is `"unset"`, which reads it as no limit (fail-open: ingest uses it so a
 * configuration error never drops data; startup validation reports the error, see `assertLimits`).
 */
export function getLimit(
  name: LimitName,
  options: { onInvalid?: "throw" | "unset" } = {},
): number | null {
  const { key, env, integer, min, rule } = CONFIG[name];
  const limits: Record<string, unknown> = useRuntimeConfig().limits ?? {};
  const value = limits[key];
  if (value === null || value === undefined || value === "") return null;
  const n = typeof value === "string" ? Number(value.trim()) : Number(value);
  if (
    typeof value === "boolean" ||
    !Number.isFinite(n) ||
    n < min ||
    (integer && !Number.isInteger(n))
  ) {
    if (options.onInvalid === "unset") return null;
    throw new Error(`${env} must be ${rule} (got "${String(value)}")`);
  }
  return n;
}

/** Throws one error naming every limit whose configured value is invalid. */
export function assertLimits(): void {
  const errors: string[] = [];
  for (const name of LIMIT_NAMES) {
    try {
      getLimit(name);
    } catch (error) {
      errors.push(error instanceof Error ? error.message : String(error));
    }
  }
  if (errors.length > 0) {
    throw new Error(`Invalid limits configuration: ${errors.join("; ")}`);
  }
}
