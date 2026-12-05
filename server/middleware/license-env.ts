import { getPlansConfig } from "../entitlements/plans-config";
import { installEnvCert } from "../license/service";
import { startEnvActivation } from "../license/lifecycle";
import { background, isWorkers } from "../utils/request-scope";

/**
 * Workers only: a `CTXFLOW_PLANS_CONFIG` that is set but invalid fails every request with 500 (Node
 * exits at startup instead, see `server/plugins/plans-config.ts`). Then installs
 * `CTXFLOW_LICENSE_CERT` on the first request of the isolate, inside its request scope, and starts
 * the activation from `CTXFLOW_LICENSE_KEY` in the background of that request.
 */
export default defineEventHandler(async () => {
  if (!isWorkers()) return;
  getPlansConfig();
  await installEnvCert();
  const activation = startEnvActivation();
  if (activation !== undefined) background(activation);
});
