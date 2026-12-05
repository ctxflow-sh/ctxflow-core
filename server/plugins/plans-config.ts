import { getLicenseCert } from "../license/cache";
import { getPlansConfig } from "../entitlements/plans-config";
import { log } from "../log";
import { isWorkers } from "../utils/request-scope";

/**
 * Node only: a core that holds a current cloud cert does not start without a valid
 * `CTXFLOW_PLANS_CONFIG`. On Workers the cert loads lazily, so there `getEntitlements` fails each
 * request with 500 instead. Self-hosted ignores the config.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  let cloud: boolean;
  try {
    const { status, payload } = await getLicenseCert();
    cloud =
      (status.state === "active" || status.state === "grace") &&
      payload?.mode === "cloud";
  } catch (error) {
    // The database is not reachable yet: requests still fail closed through `getEntitlements`.
    log.error("plans config check skipped at startup", {}, error);
    return;
  }
  if (!cloud) return;
  try {
    getPlansConfig();
  } catch {
    // Already logged with the reason. Nitro does not stop on a rejected async plugin, so exit here.
    process.exit(1);
  }
});
