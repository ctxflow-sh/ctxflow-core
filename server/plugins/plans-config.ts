import { getPlansConfig } from "../entitlements/plans-config";
import { dropLicenseCache, getLicenseCert } from "../license/cache";
import { installEnvCert } from "../license/service";
import { log } from "../log";
import { isWorkers } from "../utils/request-scope";

/**
 * Node only: a core that holds a current cloud cert at startup does not start without a valid
 * `CTXFLOW_PLANS_CONFIG`. Nitro does not wait for plugins, so this one installs
 * `CTXFLOW_LICENSE_CERT` itself first. In dev it only logs. A cert that arrives later (key
 * activation or a paste at runtime) cannot stop a running core: every request then gets 500 until
 * the config is fixed. On Workers the cert loads lazily, so there `getEntitlements` fails each
 * request with 500. Self-hosted ignores the config.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  let cloud: boolean;
  try {
    await installEnvCert();
    dropLicenseCache();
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
    if (!import.meta.dev) process.exit(1);
  }
});
