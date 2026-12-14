import {
  consentClient,
  listConnectedApps,
  revokeConsent,
} from "../../oauth/oauth.service";
import { os } from "../base";
import { session } from "../middleware";

export const oauthRouter = {
  consentClient: os.oauth.consentClient
    .use(session())
    .handler(({ input, context }) =>
      consentClient(context.auth.user.id, input.clientId, input.redirectUri),
    ),
  consents: {
    list: os.oauth.consents.list
      .use(session())
      .handler(({ context }) => listConnectedApps(context.auth.user.id)),
    // The consent is looked up by id AND user: another user's consent is NOT_FOUND.
    revoke: os.oauth.consents.revoke
      .use(session())
      .handler(async ({ input, context }) => {
        await revokeConsent(context.auth.user.id, input.consentId);
        return { ok: true as const };
      }),
  },
};
