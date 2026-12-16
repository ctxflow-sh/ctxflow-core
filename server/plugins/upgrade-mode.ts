import { defineNitroPlugin } from "nitropack/runtime";
import { exitOnStartupError } from "../utils/exit-on-startup-error";
import { isWorkers } from "../utils/request-scope";
import { upgradeMode } from "../utils/upgrade-mode";

/**
 * Refuses to start on Node with an invalid `CTXFLOW_UPGRADE_MODE`: prints the reason and exits
 * with code 1 (the server's error handlers drop the message of a thrown error). Workers do not use
 * the mode.
 */
export default defineNitroPlugin(() => {
  if (isWorkers()) return;
  try {
    upgradeMode();
  } catch (error) {
    exitOnStartupError(error, "invalid CTXFLOW_UPGRADE_MODE");
  }
});
