import {
  nextUtcDayStart,
  nextUtcMonthStart,
  utcMonthStart,
  usageSchema,
} from "#shared/limits";
import { orgEntitlements } from "../entitlements/resolve";
import { dailyUsed, hardCapOf, monthSpans } from "../limits";

/** Span usage of the active organization this UTC month against its effective limits (license first, then configuration; any member: `project:read` is held by every role). */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["read"] });
  const now = new Date();
  const { limits } = await orgEntitlements(ctx.tenantId);
  return usageSchema.parse({
    month: utcMonthStart(now).toISOString().slice(0, 7),
    spans: await monthSpans(ctx.tenantId, now),
    quota: limits["spans.per_month"] ?? null,
    hardCap: hardCapOf(limits),
    resetsAt: nextUtcMonthStart(now).toISOString(),
    exports: {
      used: await dailyUsed(ctx.tenantId, "export.per_day", now),
      limit: limits["export.per_day"] ?? null,
      resetsAt: nextUtcDayStart(now).toISOString(),
    },
  });
});
