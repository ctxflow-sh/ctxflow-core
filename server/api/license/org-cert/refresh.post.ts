import { certRejectedError, licenseCallError } from "../../../license/http";
import { getEntitlements } from "../../../entitlements/resolve";
import { licenseSourceConfigured } from "../../../license/cache";
import { requestOrgCert } from "../../../license/client";
import { installOrgCert } from "../../../license/org-cert";
import { nowSeconds, touchInstance } from "../../../license/service";

/**
 * The owner of the active organization asks the license server for the current cert of the org,
 * without waiting for the license server to push it. The cert is verified and stored as for a push,
 * and must name this org. Without a license source (see `licenseSourceConfigured`) the route does
 * not exist: 404, nothing is written and the license server is not called.
 */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, {
    // Owner only (the admin role cannot delete the organization).
    organization: ["delete"],
  });
  const entitlements = await getEntitlements(event);
  if (!(await licenseSourceConfigured(entitlements.license !== null))) {
    throw createError({ statusCode: 404, statusMessage: "Not found" });
  }
  const db = useDb();
  const { id } = await touchInstance(db, nowSeconds());
  const call = await requestOrgCert(id, tenantId);
  if (!call.ok) throw licenseCallError(call.reason);
  const result = await installOrgCert(db, call.cert, tenantId);
  if (!result.ok) throw certRejectedError(result.reason);
  return { orgId: result.orgId };
});
