import { orgCertBodySchema } from "#shared/license";
import { installOrgCert } from "../../../license/org-cert";

/**
 * The license server pushes the cert of one organization here (Cloud). No session and no secret:
 * the signature of the cert is the authentication, and the cert must verify, have scope `org`,
 * be bound to this instance and name an org that exists. 400 with the rejection code otherwise;
 * 409 `older_cert` when the license already had a newer cert. The route is open, so it is limited
 * per client address (in memory, per node) and its body is capped at 64 KiB (413), to keep it from
 * being used to burn CPU or memory.
 */
export default defineEventHandler(async (event) => {
  limitRate(`org-cert:${clientKey(event)}`, 30, 60_000);
  const { cert } = await readCappedJson(event, 64 * 1024, orgCertBodySchema);
  const result = await installOrgCert(useDb(), cert);
  if (!result.ok) {
    throw createError({
      statusCode: result.reason === "older_cert" ? 409 : 400,
      statusMessage: "Certificate rejected",
      data: { reason: result.reason },
    });
  }
  return { orgId: result.orgId };
});
