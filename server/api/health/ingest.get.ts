import { log } from "../../log";

/**
 * Ingest staleness for an external uptime monitor. `CTXFLOW_INGEST_STALE_HOURS` unset: the check
 * is off and the answer is 200 `{status:"off"}`. Otherwise 200 while the newest ingested event
 * of the deployment is newer than the threshold (or nothing was ingested yet), 503 when it is
 * older, and 503 when the database cannot be read. Body: status, age in seconds and the
 * threshold, never tenant data.
 */
export default defineEventHandler(async (event) => {
  try {
    const health = await checkIngest(ingestStaleHours());
    if (health.stale) setResponseStatus(event, 503);
    return health;
  } catch (error) {
    log.error(
      "health: ingest check failed",
      { route: getRequestURL(event).pathname },
      error,
    );
    setResponseStatus(event, 503);
    return { status: "unknown" as const, stale: null };
  }
});
