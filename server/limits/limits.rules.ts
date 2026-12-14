import type { LimitName } from "#shared/limits";

/** Env var (`CTXFLOW_LIMITS_*`) and accepted values of each limit. */
const CONFIG: Record<
  LimitName,
  { env: string; integer: boolean; min: number; rule: string }
> = {
  "spans.per_month": {
    env: "CTXFLOW_LIMITS_SPANS_PER_MONTH",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
  "spans.hard_cap_factor": {
    env: "CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR",
    integer: false,
    min: 1,
    rule: "a number of at least 1",
  },
  "export.per_day": {
    env: "CTXFLOW_LIMITS_EXPORT_PER_DAY",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
  "members.max": {
    env: "CTXFLOW_LIMITS_MEMBERS_MAX",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
  "projects.max": {
    env: "CTXFLOW_LIMITS_PROJECTS_MAX",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
  "retention.max_days": {
    env: "CTXFLOW_LIMITS_RETENTION_MAX_DAYS",
    integer: true,
    min: 1,
    rule: "a positive integer",
  },
};

const isLimitName = (name: string): name is LimitName => name in CONFIG;

/** The limit names, to validate them all. */
export const LIMIT_NAMES: readonly LimitName[] =
  Object.keys(CONFIG).filter(isLimitName);

/**
 * Value of a named limit from the process environment (read at request time, so it also works on
 * Workers, where `vars` appear in `process.env`), or null when unset or empty (no value means
 * no limit). The code holds no figures. A value that is set and invalid throws,
 * unless `onInvalid` is `"unset"`, which reads it as no limit (fail-open: ingest uses it so a
 * configuration error never drops data; startup validation reports the error, see `assertLimits`).
 */
export function getLimit(
  name: LimitName,
  options: { onInvalid?: "throw" | "unset" } = {},
): number | null {
  const { env, integer, min, rule } = CONFIG[name];
  const value = process.env[env]?.trim();
  if (value === undefined || value === "") return null;
  const n = Number(value);
  if (!Number.isFinite(n) || n < min || (integer && !Number.isInteger(n))) {
    if (options.onInvalid === "unset") return null;
    throw new Error(`${env} must be ${rule} (got "${value}")`);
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

/** `YYYY-MM-DD` of a UTC instant, the value of a `date` column. */
export const dateOf = (at: Date): string => at.toISOString().slice(0, 10);

/** Spans at which ingest stops (`spans.per_month` x `spans.hard_cap_factor`) given effective limits, or null (no cap). */
export function hardCapOf(
  limits: Readonly<Record<string, number>>,
): number | null {
  const quota = limits["spans.per_month"];
  const factor = limits["spans.hard_cap_factor"];
  return quota === undefined || factor === undefined
    ? null
    : Math.ceil(quota * factor);
}
