import { renewLicense } from "../../license/lifecycle";
import { licenseCallError } from "../../license/http";

/**
 * "Renew now": renews the cert at the license server and stores it, so a plan change shows up without
 * a restart. Errors as in `activate`; 409 `not_activated` when the instance has no renewal token. A
 * failure keeps the stored cert.
 */
export default defineEventHandler(async (event) => {
  await requireInstanceAdmin(event);
  const result = await renewLicense(useDb(), { force: true });
  if (!result.ok) throw licenseCallError(result.reason);
  return result.status;
});
