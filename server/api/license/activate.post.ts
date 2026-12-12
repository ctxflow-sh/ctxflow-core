import { activateBodySchema } from "#shared/license";
import { activateLicense } from "../../license/lifecycle";
import { licenseCallError } from "../../license/http";

/**
 * Activates the instance with a license key (the form) or an activation token (the email link).
 * Both go through the same call to the license server. 400 `invalid_credential`, 409 `max_instances`,
 * 410 `license_cancelled`, 502 `unreachable`.
 */
export default defineEventHandler(async (event) => {
  await requireInstanceAdmin(event);
  const body = await readValidatedBody(event, activateBodySchema.parse);
  const result = await activateLicense(
    useDb(),
    "key" in body
      ? { key: body.key }
      : { activation_token: body.activation_token },
  );
  if (!result.ok) throw licenseCallError(result.reason);
  return result.status;
});
