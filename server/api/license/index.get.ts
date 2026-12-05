import { readLicenseStatus } from "../../license/service";

/** License status of the instance: state, plan, features, `exp`, `sub_end` and the `instance_id`. */
export default defineEventHandler(async (event) => {
  await requireSession(event);
  return readLicenseStatus(useDb());
});
