import {
  signingKeyResponseSchema,
  type SigningKeyResponse,
} from "#shared/adapters";
import { loadPublicSigningKey } from "../../control/signing";

/**
 * Public half of the deployment signing key (what a worker pins), or null when the deployment has
 * no usable key. Read-only: the private key is never exposed.
 */
export default defineEventHandler(
  async (event): Promise<SigningKeyResponse> => {
    await requirePermission(event, { adapter: ["read"] });
    return signingKeyResponseSchema.parse({
      signingKey: loadPublicSigningKey(),
    });
  },
);
