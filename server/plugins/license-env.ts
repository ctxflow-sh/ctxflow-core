import { log } from "../log";
import { installCert } from "../license/service";

/**
 * Installs the cert of `CTXFLOW_LICENSE_CERT` (raw JSON text) at startup. An invalid or older cert
 * is logged and ignored: the instance keeps what it had (or runs as community), it never fails to start.
 */
export default defineNitroPlugin(async () => {
  const raw = process.env.CTXFLOW_LICENSE_CERT;
  if (raw === undefined || raw.trim() === "") return;
  try {
    const result = await runInScope(() => installCert(useDb(), raw.trim()));
    if (!result.ok)
      log.warn("license.env_cert_rejected", { reason: result.reason });
  } catch (error) {
    log.error("license.env_cert_failed", {}, error);
  }
});
