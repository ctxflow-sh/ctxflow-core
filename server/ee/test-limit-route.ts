// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import { checkLimit, getEntitlements } from "../entitlements/resolve";

/**
 * Count-limit route of the test build, mounted by `nuxt.config.ts` only when `CTXFLOW_TEST_BUILD=1`.
 * `?limit=<name>&current=<n>` runs `checkLimit` with `n` items that already exist.
 */
export default defineEventHandler(async (event) => {
  const query = getQuery(event);
  const current = Number(query.current);
  if (typeof query.limit !== "string" || !Number.isInteger(current)) {
    throw createError({ statusCode: 400, statusMessage: "Bad query" });
  }
  checkLimit(await getEntitlements(event), query.limit, current);
  return { ok: true };
});
