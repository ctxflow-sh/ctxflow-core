/**
 * Contract of the programmatic credentials: the service keys of an organization (CI) and the
 * personal access tokens of a user (scripts). Both are managed with a session; the secret is in the
 * create response only.
 */
import { z } from "zod";
import {
  createdPersonalTokenSchema,
  createdServiceKeySchema,
  createPersonalTokenSchema,
  createServiceKeySchema,
  personalTokenSummarySchema,
  serviceKeySummarySchema,
} from "../credentials";
import { errors, sessionErrors, tenantErrors } from "./errors";
import { idSchema, noInput, route } from "./conventions";

const serviceKeysPath = "/organization/service-keys";
const personalTokensPath = "/account/personal-tokens";

const keyParams = z.object({ keyId: idSchema });

const notFoundErrors = { ...tenantErrors, NOT_FOUND: errors.NOT_FOUND };
const bodyErrors = { ...tenantErrors, VALIDATION: errors.VALIDATION };

export const credentialsContract = {
  serviceKeys: {
    list: route({
      method: "GET",
      path: serviceKeysPath,
      operationId: "listServiceKeys",
      tags: ["Service keys"],
      summary: "Service keys of the organization, newest first",
      description:
        "Revoked keys are included; expired keys are removed from time to time. Never includes the secret or its hash.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.array(serviceKeySummarySchema))
      .errors(tenantErrors),
    create: route({
      method: "POST",
      path: serviceKeysPath,
      operationId: "createServiceKey",
      tags: ["Service keys"],
      summary: "Creates a service key",
      description:
        "A key owned by the organization, with a role (`viewer`, `member` or `admin`, never above the creator's) and, optionally, one project it is limited to. The full secret is in this response only.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(createServiceKeySchema)
      .output(createdServiceKeySchema)
      .errors({ ...bodyErrors, NOT_FOUND: errors.NOT_FOUND }),
    revoke: route({
      method: "POST",
      path: `${serviceKeysPath}/{keyId}/revoke`,
      operationId: "revokeServiceKey",
      tags: ["Service keys"],
      summary: "Revokes a service key",
      description:
        "The key stops working at once, even when its creator has left the organization.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(keyParams)
      .output(serviceKeySummarySchema)
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
  },
  personalTokens: {
    list: route({
      method: "GET",
      path: personalTokensPath,
      operationId: "listPersonalTokens",
      tags: ["Personal tokens"],
      summary: "Personal access tokens of the caller, newest first",
      description:
        "Every token of the user, in any organization. Never includes the secret or its hash.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.array(personalTokenSummarySchema))
      .errors(sessionErrors),
    create: route({
      method: "POST",
      path: personalTokensPath,
      operationId: "createPersonalToken",
      tags: ["Personal tokens"],
      summary: "Creates a personal access token",
      description:
        "Fixed to the active organization of the session and acting with the caller's role there. It expires in 1 to 365 days. The full secret is in this response only.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(createPersonalTokenSchema)
      .output(createdPersonalTokenSchema)
      .errors(bodyErrors),
    revoke: route({
      method: "POST",
      path: `${personalTokensPath}/{keyId}/revoke`,
      operationId: "revokePersonalToken",
      tags: ["Personal tokens"],
      summary: "Revokes a personal access token of the caller",
      description: "Only the owner of the token can revoke it.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(keyParams)
      .output(personalTokenSummarySchema)
      .errors({ ...sessionErrors, NOT_FOUND: errors.NOT_FOUND }),
  },
};
