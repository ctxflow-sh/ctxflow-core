import type { LimitName } from "#shared/limits";
import { getOrgLimit, orgEntitlements } from "../entitlements/resolve";
import { logLine } from "../log";
import { withTenant } from "../utils/tenant";
import * as repo from "./limits.repo";
import { hardCapOf } from "./limits.rules";

/** Spans an organization ingested in the UTC month of `at` (sum of its environment counters). */
export function monthSpans(tenantId: string, at: Date): Promise<number> {
  return withTenant({ tenantId }, (uow) =>
    repo.sumMonthSpans(uow, tenantId, at),
  );
}

/**
 * Hard cap of an organization, from its effective limits (license first, then configuration), or
 * null (no cap). Ingest fails open: an invalid configured value counts as unset and a failed
 * license read is logged and counts as no cap, because ingest must not drop data on an error.
 */
export async function hardCap(tenantId: string): Promise<number | null> {
  try {
    return hardCapOf((await orgEntitlements(tenantId)).limits);
  } catch (error) {
    logLine(
      "error",
      "limits: could not read the limits, no hard cap",
      {},
      error,
    );
    return null;
  }
}

/** Units of the named per-day limit already used by an organization on the UTC day of `at`. Reads only. */
export function dailyUsed(
  tenantId: string,
  name: LimitName,
  at: Date,
): Promise<number> {
  return withTenant({ tenantId }, (uow) =>
    repo.usedOnDay(uow, tenantId, name, at),
  );
}

/**
 * Takes one unit of the named per-day limit of an organization, atomically (one conditional
 * upsert: concurrent callers cannot pass the limit together). Returns false, and takes nothing,
 * when the day's units are used up. Always true when the limit is unset.
 */
export async function consumeDaily(
  tenantId: string,
  name: LimitName,
  at: Date,
): Promise<boolean> {
  const limit = await getOrgLimit(tenantId, name);
  if (limit === null) return true;
  return withTenant({ tenantId }, (uow) =>
    repo.takeDailyUnit(uow, tenantId, name, at, limit),
  );
}
