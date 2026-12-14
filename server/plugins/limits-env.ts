import { defineNitroPlugin } from "nitropack/runtime";
import { assertLimits } from "../limits";
import { isWorkers } from "../utils/request-scope";

/**
 * Validates the named limits once at startup. On Node an invalid value stops the boot; on Workers
 * there is no boot to stop, so it is logged once and ingest treats the value as unset.
 */
export default defineNitroPlugin(() => {
  try {
    assertLimits();
  } catch (error) {
    if (!isWorkers()) throw error;
    console.error(error instanceof Error ? error.message : error);
  }
});
