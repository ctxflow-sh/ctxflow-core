import type { KeyIssuer } from "../credentials/credentials.service";
import { useAuth } from "./auth";

/**
 * The `KeyIssuer` of the services: mints keys through the api-key plugin of Better Auth. It is a
 * server call (no request headers), so the plugin takes the owner from `userId` and
 * `organizationId` and, for a service key, checks that the user holds `apiKey.create` there.
 */
export function authKeyIssuer(): KeyIssuer {
  return {
    async issue(request) {
      const created = await useAuth().api.createApiKey({
        body: {
          configId: request.kind,
          name: request.name,
          expiresIn: request.expiresInSeconds,
          metadata: request.metadata,
          userId: request.userId,
          ...(request.kind === "service"
            ? { organizationId: request.organizationId }
            : {}),
        },
      });
      return { id: created.id, secret: created.key };
    },
  };
}
