import type { LimitName } from "#shared/limits";

/** `runtimeConfig.limits` key and env var (`NUXT_LIMITS_*`) of each limit. */
const CONFIG: Record<LimitName, { key: string; env: string }> = {
  "spans.per_month": {
    key: "spansPerMonth",
    env: "NUXT_LIMITS_SPANS_PER_MONTH",
  },
  "spans.hard_cap_factor": {
    key: "spansHardCapFactor",
    env: "NUXT_LIMITS_SPANS_HARD_CAP_FACTOR",
  },
  "export.per_day": { key: "exportPerDay", env: "NUXT_LIMITS_EXPORT_PER_DAY" },
};

/**
 * Value of a named limit from runtime configuration, or null when unset or empty (no value means
 * no limit). The code holds no figures (ADR-022 point 10); a set value that is not a positive
 * number stops the request instead of silently lifting the limit.
 */
export function getLimit(name: LimitName): number | null {
  const { key, env } = CONFIG[name];
  const limits: Record<string, unknown> = useRuntimeConfig().limits ?? {};
  const value = limits[key];
  if (value === null || value === undefined || value === "") return null;
  const n = Number(value);
  if (!Number.isFinite(n) || n <= 0) {
    throw new Error(`${env} must be a positive number`);
  }
  return n;
}
