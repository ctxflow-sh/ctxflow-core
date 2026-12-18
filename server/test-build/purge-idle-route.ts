import { defineEventHandler } from "h3";
import { whenTaskIdle } from "../jobs/kick";

/** Test build only (`CTXFLOW_TEST_BUILD=1`): answers once the kicked purge sweep has finished. */
export default defineEventHandler(async () => {
  await whenTaskIdle("purge:sweep");
  return { ok: true };
});
