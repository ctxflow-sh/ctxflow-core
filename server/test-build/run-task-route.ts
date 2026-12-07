/** The scheduled tasks a test may run on demand. */
const TASKS: ReadonlySet<string> = new Set([
  "normalize:sweep",
  "text:sweep",
  "purge:sweep",
  "ledger:sweep",
]);

/**
 * Test-build route, mounted by `nuxt.config.ts` only when `CTXFLOW_TEST_BUILD=1`: runs a scheduled
 * task now, so a test does not wait for the minute cron. Runs it twice: Nitro's `runTask` hands back
 * the run in progress when there is one (the cron, say), and that run listed what was due before the
 * request; the second run starts after it ends, so it sees what the test just set up.
 */
export default defineEventHandler(async (event) => {
  const name = decodeURIComponent(getRouterParam(event, "name") ?? "");
  if (!TASKS.has(name)) {
    throw createError({ statusCode: 404, statusMessage: "unknown task" });
  }
  await runTask(name);
  return await runTask(name);
});
