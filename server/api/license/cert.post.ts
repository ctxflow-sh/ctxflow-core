import { pasteCertBodySchema } from "#shared/license";
import { dropLicenseCache } from "../../license/cache";
import { installCert } from "../../license/service";

/**
 * Stores a pasted cert (air-gap, or the cert of our own deployment) after verifying it. 400 with the
 * rejection code when it does not verify; 409 `older_cert` when the license already had a newer one.
 */
export default defineEventHandler(async (event) => {
  await requireInstanceAdmin(event);
  const { cert } = await readValidatedBody(event, pasteCertBodySchema.parse);
  const result = await installCert(useDb(), cert);
  dropLicenseCache();
  if (!result.ok) {
    throw createError({
      statusCode: result.reason === "older_cert" ? 409 : 400,
      statusMessage: "Certificate rejected",
      data: { reason: result.reason },
    });
  }
  return result.status;
});
