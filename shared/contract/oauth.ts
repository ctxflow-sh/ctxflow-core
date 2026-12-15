/**
 * Contract of the OAuth consent screens: what the consent page reads about the client of an
 * authorization request, and the apps a user approved (list and revoke). All of it is for the web
 * UI and takes a session; a consent is only ever the caller's own.
 */
import { z } from "zod";
import { errors, sessionErrors } from "./errors";
import { idSchema, noInput, route } from "./conventions";

const oauthClientOriginSchema = z.enum(["cimd", "cli", "dcr"]);

/** What the consent page needs about the client of an authorization request and about the user. */
const consentClientSchema = z.object({
  clientId: z.string(),
  name: z.string(),
  origin: oauthClientOriginSchema,
  /** Host of the `client_id` URL of a CIMD client (the domain "Verified by domain" vouches for); null for any other. */
  host: z.string().nullable(),
  /** False for a CIMD client with a redirect address outside the origin of its `client_id` (loopback aside): the domain does not vouch for it. True for any other client. */
  redirectsBound: z.boolean(),
  /** False when the redirect address of the request is not one the client registered. */
  redirectUriRegistered: z.boolean(),
  /** The organizations of the user, with the role of the user in each. */
  organizations: z.array(
    z.object({ id: idSchema, name: z.string(), role: z.string() }),
  ),
});

/** An app the user approved for an organization. */
const connectedAppSchema = z.object({
  id: idSchema,
  clientName: z.string(),
  origin: oauthClientOriginSchema,
  host: z.string().nullable(),
  redirectsBound: z.boolean(),
  organizationId: idSchema.nullable(),
  organizationName: z.string().nullable(),
  approvedAt: z.iso.datetime(),
  lastUsedAt: z.iso.datetime().nullable(),
});

const consentsPath = "/account/oauth-consents";

export const oauthContract = {
  consentClient: route({
    method: "GET",
    path: "/oauth/consent-client",
    operationId: "getOAuthConsentClient",
    tags: ["OAuth"],
    summary: "The client of an authorization request, for the consent page",
    description:
      "Name, how it registered, whether the redirect address is registered, and the organizations of the caller with their role. NOT_FOUND for an unknown or disabled client.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(
      z.object({
        clientId: z.string().min(1).max(2048),
        redirectUri: z.string().min(1).max(2048).optional(),
      }),
    )
    .output(consentClientSchema)
    .errors({
      ...sessionErrors,
      NOT_FOUND: errors.NOT_FOUND,
      VALIDATION: errors.VALIDATION,
    }),
  consents: {
    list: route({
      method: "GET",
      path: consentsPath,
      operationId: "listOAuthConsents",
      tags: ["OAuth"],
      summary: "Apps the caller approved, newest first",
      description: "Only the caller's own consents, in any organization.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.array(connectedAppSchema))
      .errors(sessionErrors),
    revoke: route({
      method: "POST",
      path: `${consentsPath}/{consentId}/revoke`,
      operationId: "revokeOAuthConsent",
      tags: ["OAuth"],
      summary: "Revokes an app the caller approved",
      description:
        "The app stops working at once and its refresh tokens are deleted. Only the owner of the consent can revoke it.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(z.object({ consentId: idSchema }))
      .output(z.object({ ok: z.literal(true) }))
      .errors({
        ...sessionErrors,
        NOT_FOUND: errors.NOT_FOUND,
        VALIDATION: errors.VALIDATION,
      }),
  },
};
