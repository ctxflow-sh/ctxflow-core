import { installEnvCert } from "../license/service";
import { isWorkers } from "../utils/request-scope";

/** Workers only: installs `CTXFLOW_LICENSE_CERT` on the first request of the isolate, inside its request scope. */
export default defineEventHandler(async () => {
  if (isWorkers()) await installEnvCert();
});
