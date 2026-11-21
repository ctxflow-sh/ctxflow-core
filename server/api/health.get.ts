import { sql } from "drizzle-orm";
import { SEMCONV_VERSION } from "../semconv";

/** Liveness and database reachability. */
export default defineEventHandler(async (event) => {
  try {
    await useDb().execute(sql`select 1`);
    return {
      status: "ok" as const,
      db: "ok" as const,
      semconv: SEMCONV_VERSION,
    };
  } catch {
    setResponseStatus(event, 503);
    return {
      status: "degraded" as const,
      db: "unreachable" as const,
      semconv: SEMCONV_VERSION,
    };
  }
});
