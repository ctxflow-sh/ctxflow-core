import { licenseStatusReducedSchema } from "#shared/license";
import { getLicenseStatus } from "../../license/cache";

/**
 * License status of the instance: state, plan, features, `exp`, `sub_end`, `instance_id`, the last
 * renewal and the clock skew against the license server, plus `canManage` (whether the caller is an
 * instance admin). Read from the per-node cache (at most `CTXFLOW_LICENSE_CACHE_SECONDS` old); the writes of
 * this node refresh it at once. Non-admins get the reduced shape (no instance id, skew value, key
 * source or last renewal).
 */
export default defineEventHandler(async (event) => {
  const { user } = await requireSession(event);
  const status = await getLicenseStatus();
  if (isInstanceAdmin(user)) return { ...status, canManage: true as const };
  return {
    ...licenseStatusReducedSchema.parse(status),
    canManage: false as const,
  };
});
