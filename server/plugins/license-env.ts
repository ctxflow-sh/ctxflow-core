import { installEnvCert } from "../license/service";
import { isWorkers } from "../utils/request-scope";

/**
 * Installs `CTXFLOW_LICENSE_CERT` at startup on Node. On Workers a plugin runs in the global scope,
 * where DB sockets and `crypto.randomUUID` are forbidden: there `server/middleware/license-env.ts`
 * installs it on the first request.
 */
export default defineNitroPlugin(async () => {
  if (!isWorkers()) await installEnvCert();
});
