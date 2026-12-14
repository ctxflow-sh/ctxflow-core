import { clientKey, limitRate } from "../../../utils/rate-limit";
import { defineEventHandler } from "h3";
import { readCappedJson } from "../../../utils/read-capped-json";
import { useDb } from "../../../utils/db";
import { orgCertBodySchema } from "#shared/license";
import { certRejectedError } from "../../../license/http";
import { installOrgCert } from "../../../license/org-cert";

/**
 * The license server pushes the cert of one organization here (Cloud). No session and no secret:
 * the signature of the cert is the authentication, and the cert must verify, have scope `org`,
 * be bound to this instance and name an org that exists. 400 with the rejection code otherwise;
 * 409 `older_cert` when the license already had a newer cert. The route is open, so it is limited
 * per client address (in memory, per node) and its body is capped at 64 KiB (413), to keep it from
 * being used to burn CPU or memory.
 *
 * Why it stays h3 and out of the contract: oRPC decodes the whole body before any middleware runs
 * (@orpc/server 1.17.3), so the streamed 64 KiB cap and the rate limit must run first. Moving it
 * would drop both protections.
 */
export default defineEventHandler(async (event) => {
  limitRate(`org-cert:${clientKey(event)}`, 30, 60_000);
  const { cert } = await readCappedJson(event, 64 * 1024, orgCertBodySchema);
  const result = await installOrgCert(useDb(), cert);
  if (!result.ok) throw certRejectedError(result.reason);
  return { orgId: result.orgId };
});
