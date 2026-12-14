import { defineEventHandler } from "h3";
import { installEnvCert } from "../license/service";
import { startEnvActivation } from "../license/lifecycle";
import { background, isWorkers } from "../utils/request-scope";

/**
 * Workers only: installs `CTXFLOW_LICENSE_CERT` on the first request of the isolate, inside its
 * request scope, and starts the activation from `CTXFLOW_LICENSE_KEY` in the background of that
 * request (on Node `server/plugins/license-env.ts` does both at startup).
 */
export default defineEventHandler(async () => {
  if (!isWorkers()) return;
  await installEnvCert();
  const activation = startEnvActivation();
  if (activation !== undefined) background(activation);
});
