import { clientKey, limitRate } from "../../../http/rate-limit";
import { defineEventHandler } from "h3";
import { readCappedJson } from "../../../http/read-capped-json";
import { orgCertBodySchema } from "#shared/license";
import { DomainError } from "../../../errors";
import { h3ErrorOf } from "../../../http/domain-to-h3";
import { installOrgCert } from "../../../license/license.service";

/**
 * The license server pushes the cert of one organization here (per-organization licence). No session and no secret:
 * the signature of the cert is the authentication, and the cert must verify, have scope `org`,
 * be bound to this instance and name an org that exists. 400 with the rejection code otherwise;
 * 409 `older_cert` when the license already had a newer cert. The service throws a `DomainError`;
 * it is turned into a plain h3 error here (without `cause`) so the envelope keeps the generic
 * `BAD_REQUEST` / `CONFLICT` code the license server has always seen. The route is open, so it is limited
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
  try {
    return await installOrgCert(cert);
  } catch (error) {
    if (error instanceof DomainError) throw h3ErrorOf(error);
    throw error;
  }
});
