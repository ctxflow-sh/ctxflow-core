import { licenseStatusReducedSchema } from "#shared/license";
import { dropLicenseCache, getLicenseStatus } from "../../license/cache";
import { nowSeconds, touchInstance } from "../../license/service";

/**
 * License status of the instance: state, plan, features, `exp`, `sub_end`, `instance_id`, the last
 * renewal and the clock skew against the license server, plus `canManage` (whether the caller is an
 * instance admin). Read from the per-node cache (at most `CTXFLOW_LICENSE_CACHE_SECONDS` old); the writes of
 * this node refresh it at once. Non-admins get the reduced shape (no instance id, skew value, key
 * source or last renewal).
 */
export default defineEventHandler(async (event) => {
  const { user } = await requireSession(event);
  let status = await getLicenseStatus();
  if (isInstanceAdmin(user)) {
    // An instance that never stored a license has no id yet: an admin looking at the page creates it.
    if (status.instanceId === "") {
      await touchInstance(useDb(), nowSeconds());
      dropLicenseCache();
      status = await getLicenseStatus();
    }
    return { ...status, canManage: true as const };
  }
  return {
    ...licenseStatusReducedSchema.parse(status),
    canManage: false as const,
  };
});
