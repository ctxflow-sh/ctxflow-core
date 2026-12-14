// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import { createError, defineEventHandler, getQuery } from "h3";
import { checkLimit } from "../entitlements/resolve";
import { getEntitlements } from "../http/get-entitlements";
import { LIMIT_NAMES } from "../limits/limits.rules";

/**
 * Count-limit route of the test build, mounted by `nitro.config.ts` only when `CTXFLOW_TEST_BUILD=1`.
 * `?limit=<name>&current=<n>` runs `checkLimit` with `n` items that already exist.
 */
export default defineEventHandler(async (event) => {
  const query = getQuery(event);
  const current = Number(query.current);
  const name = LIMIT_NAMES.find((candidate) => candidate === query.limit);
  if (name === undefined || !Number.isInteger(current)) {
    throw createError({ statusCode: 400, statusMessage: "Bad query" });
  }
  checkLimit(await getEntitlements(event), name, current);
  return { ok: true };
});
