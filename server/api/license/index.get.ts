import { getLicenseStatus } from "../../license/cache";

/**
 * License status of the instance: state, plan, features, `exp`, `sub_end`, `instance_id`, the last
 * renewal and the clock skew against the license server, plus `canManage` (whether the caller is an
 * instance admin). Read from the per-node cache (at most `licenseCacheSeconds` old); the writes of
 * this node refresh it at once.
 */
export default defineEventHandler(async (event) => {
  const { user } = await requireSession(event);
  return { ...(await getLicenseStatus()), canManage: isInstanceAdmin(user) };
});
