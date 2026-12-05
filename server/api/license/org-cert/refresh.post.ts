import { licenseCallError } from "../../../license/http";
import { requestOrgCert } from "../../../license/client";
import { installOrgCert } from "../../../license/org-cert";
import { nowSeconds, touchInstance } from "../../../license/service";

/**
 * The owner of the active organization asks the license server for the current cert of the org, for
 * after a checkout return (the server also pushes it, but this does not wait for the push). The
 * cert is verified and stored as for a push, and must name this org.
 */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, {
    // Owner only (the admin role cannot delete the organization).
    organization: ["delete"],
  });
  const db = useDb();
  const { id } = await touchInstance(db, nowSeconds());
  const call = await requestOrgCert(id, tenantId);
  if (!call.ok) throw licenseCallError(call.reason);
  const result = await installOrgCert(db, call.cert, tenantId);
  if (!result.ok) {
    throw createError({
      statusCode: result.reason === "older_cert" ? 409 : 400,
      statusMessage: "Certificate rejected",
      data: { reason: result.reason },
    });
  }
  return { orgId: result.orgId };
});
