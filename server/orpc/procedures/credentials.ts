import {
  toPersonalTokenSummary,
  toServiceKeySummary,
} from "../../credentials/credentials.rules";
import * as credentials from "../../credentials/credentials.service";
import { authKeyIssuer } from "../../http/credential-issuer";
import { os } from "../base";
import { permission, session } from "../middleware";

export const credentialsRouter = {
  serviceKeys: {
    list: os.credentials.serviceKeys.list
      .use(permission({ apiKey: ["read"] }))
      .handler(async ({ context }) =>
        (await credentials.listServiceKeys(context.tenant)).map(
          toServiceKeySummary,
        ),
      ),
    create: os.credentials.serviceKeys.create
      .use(permission({ apiKey: ["create"] }))
      .handler(async ({ input, context }) => {
        const { row, secret } = await credentials.createServiceKey(
          context.tenant,
          input,
          authKeyIssuer(),
        );
        return { ...toServiceKeySummary(row), secret };
      }),
    revoke: os.credentials.serviceKeys.revoke
      .use(permission({ apiKey: ["revoke"] }))
      .handler(async ({ input, context }) =>
        toServiceKeySummary(
          await credentials.revokeServiceKey(context.tenant, input.keyId),
        ),
      ),
  },
  personalTokens: {
    list: os.credentials.personalTokens.list
      .use(session())
      .handler(async ({ context }) =>
        (await credentials.listPersonalTokens(context.auth.user.id)).map(
          toPersonalTokenSummary,
        ),
      ),
    // Membership is the only requirement: the token acts with the caller's own role.
    create: os.credentials.personalTokens.create
      .use(permission({ project: ["read"] }))
      .handler(async ({ input, context }) => {
        const { row, secret } = await credentials.createPersonalToken(
          context.tenant,
          input,
          authKeyIssuer(),
        );
        return { ...toPersonalTokenSummary(row), secret };
      }),
    revoke: os.credentials.personalTokens.revoke
      .use(session())
      .handler(async ({ input, context }) =>
        toPersonalTokenSummary(
          await credentials.revokePersonalToken(
            context.auth.user.id,
            input.keyId,
          ),
        ),
      ),
  },
};
