import { defineEventHandler } from "h3";
import { whenPurgeIdle } from "../purge/kick";

/** Test build only (`CTXFLOW_TEST_BUILD=1`): answers once the kicked purge sweep has finished. */
export default defineEventHandler(async () => {
  await whenPurgeIdle();
  return { ok: true };
});
