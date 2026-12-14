import { createError, defineEventHandler, readBody } from "h3";
import { z } from "zod";
import { revokeConsent } from "../oauth/oauth.service";

const bodySchema = z.object({ userId: z.string(), consentId: z.string() });

/**
 * Test-build route `POST /api/_test/revoke-consent`: runs the service behind `oauth.consents.revoke`
 * (the connected apps screen) with any user id, so an integration test can revoke without a session.
 */
export default defineEventHandler(async (event) => {
  const parsed = bodySchema.safeParse(await readBody(event));
  if (!parsed.success) {
    throw createError({ statusCode: 400, statusMessage: "invalid body" });
  }
  await revokeConsent(parsed.data.userId, parsed.data.consentId);
  return { ok: true };
});
