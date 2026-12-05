import { pasteCertBodySchema } from "#shared/license";
import { installCert } from "../../license/service";

/**
 * Stores a pasted cert (air-gap, or the cert of our own deployment) after verifying it. 400 with the
 * rejection code when it does not verify; 409 `older_cert` when the same license already has a newer one.
 */
export default defineEventHandler(async (event) => {
  // TODO(T5): restrict to the instance admins (CTXFLOW_INSTANCE_ADMINS; without it, the owner of the first org).
  await requireSession(event);
  const { cert } = await readValidatedBody(event, pasteCertBodySchema.parse);
  const result = await installCert(useDb(), cert);
  if (!result.ok) {
    throw createError({
      statusCode: result.reason === "older_cert" ? 409 : 400,
      statusMessage: "Certificate rejected",
      data: { reason: result.reason },
    });
  }
  return result.status;
});
