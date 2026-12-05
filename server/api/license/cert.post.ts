import { and, eq } from "drizzle-orm";
import { pasteCertBodySchema } from "#shared/license";
import { member } from "../../db/schema";
import { installCert } from "../../license/service";

/**
 * Stores a pasted cert (air-gap, or the cert of our own deployment) after verifying it. 400 with the
 * rejection code when it does not verify; 409 `older_cert` when the license already had a newer one.
 */
export default defineEventHandler(async (event) => {
  const { user } = await requireSession(event);
  // TODO(T5): replace with the instance-admin rule (CTXFLOW_INSTANCE_ADMINS; without it, the owner of the first org).
  const [owner] = await useDb()
    .select({ id: member.id })
    .from(member)
    .where(and(eq(member.userId, user.id), eq(member.role, "owner")))
    .limit(1);
  if (!owner) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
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
