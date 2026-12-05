import {
  nextUtcDayStart,
  nextUtcMonthStart,
  utcMonthStart,
  usageSchema,
} from "#shared/limits";
import { dailyUsed, getLimit, hardCap, monthSpans } from "../limits";

/** Span usage of the active organization this UTC month against its named limits (any member: `project:read` is held by every role). */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["read"] });
  const now = new Date();
  const quota = getLimit("spans.per_month", { onInvalid: "unset" });
  return usageSchema.parse({
    month: utcMonthStart(now).toISOString().slice(0, 7),
    spans: await monthSpans(ctx.tenantId, now),
    quota,
    hardCap: hardCap(),
    resetsAt: nextUtcMonthStart(now).toISOString(),
    exports: {
      used: await dailyUsed(ctx.tenantId, "export.per_day", now),
      limit: getLimit("export.per_day", { onInvalid: "unset" }),
      resetsAt: nextUtcDayStart(now).toISOString(),
    },
  });
});
