import { getPlansConfig } from "../entitlements/plans-config";
import { installEnvCert } from "../license/service";
import { isWorkers } from "../utils/request-scope";

/**
 * Node only: a core whose `CTXFLOW_PLANS_CONFIG` is set but invalid does not start. Nitro does not
 * wait for plugins, so this one installs `CTXFLOW_LICENSE_CERT` first, then checks the config. In
 * dev an invalid config is logged once and treated as absent. An absent config is fine: `free` then
 * has no limits. On Workers the check runs on each request instead
 * (`server/middleware/license-env.ts`), and fails it with 500.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  try {
    await installEnvCert();
  } finally {
    try {
      getPlansConfig();
    } catch {
      // Already logged with the reason. Nitro does not stop on a rejected async plugin, so exit here.
      process.exit(1);
    }
  }
});
