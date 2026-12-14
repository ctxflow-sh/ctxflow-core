import { defineNitroPlugin } from "nitropack/runtime";
import { installEnvCert } from "../license/service";
import { startEnvActivation } from "../license/lifecycle";
import { isWorkers } from "../utils/request-scope";

/**
 * Installs `CTXFLOW_LICENSE_CERT` and starts the activation from `CTXFLOW_LICENSE_KEY` at startup on
 * Node (the activation does not delay startup). On Workers a plugin runs in the global scope, where
 * DB sockets and `crypto.randomUUID` are forbidden: there `server/middleware/license-env.ts` does it
 * on the first request.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  await installEnvCert();
  void startEnvActivation();
});
