/**
 * The OAuth 2.1 authorization server of the Better Auth instance: the `jwt` plugin that signs the
 * access tokens, `@better-auth/oauth-provider` (authorize, consent, token, revoke, registration)
 * and `@better-auth/cimd` (clients that publish their own metadata document). The switches come
 * from the environment (`parseOAuthEnv`); a method that is off is not served and not advertised.
 */
import { cimd } from "@better-auth/cimd";
import { oauthProvider } from "@better-auth/oauth-provider";
import { jwt } from "better-auth/plugins";
import {
  OAUTH_ACCESS_TOKEN_TTL,
  OAUTH_CONSENT_PATH,
  OAUTH_JWT_ALG,
  OAUTH_SCOPE_API,
  OAUTH_SCOPE_OFFLINE,
  OAUTH_SCOPES,
} from "#shared/oauth";
import {
  consentOrganization,
  needsOrganizationChoice,
} from "../oauth/oauth.service";
import type { OAuthConfig, OAuthIdentity } from "../oauth/oauth.rules";
import { asApiError } from "./auth-hooks";
import { fetchClientMetadataResource } from "./oauth-cimd";

/**
 * Paths of the plugins that `/api/auth/*` does not serve, and why:
 * - `/token` (jwt plugin): turns the cookie session of a browser into a signed JWT; it would hand
 *   out a bearer credential from a cookie. The access tokens come from `/oauth2/token` only.
 * - `/oauth2/create-client`, `/get-client`, `/get-clients`, `/update-client`, `/delete-client`,
 *   `/client/rotate-secret`, `/client/rotate-keys`: client management by any logged-in user. A
 *   client is registered by CIMD, by the limited dynamic registration or by `pnpm oauth:client`.
 * - `/oauth2/get-consent`, `/get-consents`, `/update-consent`, `/delete-consent`: consents are
 *   listed and revoked by our own procedures, which scope them to the user.
 * - `/oauth2/introspect`: there is no resource server outside this one, which checks tokens itself.
 * - `/oauth2/userinfo`, `/oauth2/end-session`, `/oauth2/end-session/confirm`: OpenID Connect
 *   only; the server issues no ID token (no `openid` scope).
 * `disabledPaths` closes the HTTP router only: `auth.api.*` calls from the server still work. The
 * `/admin/oauth2/*` endpoints and the discovery documents have no HTTP route in the plugin.
 */
const OAUTH_DISABLED_PATHS = [
  "/token",
  "/oauth2/create-client",
  "/oauth2/get-client",
  "/oauth2/get-clients",
  "/oauth2/update-client",
  "/oauth2/delete-client",
  "/oauth2/client/rotate-secret",
  "/oauth2/client/rotate-keys",
  "/oauth2/get-consent",
  "/oauth2/get-consents",
  "/oauth2/update-consent",
  "/oauth2/delete-consent",
  "/oauth2/introspect",
  "/oauth2/userinfo",
  "/oauth2/end-session",
  "/oauth2/end-session/confirm",
];

/** The paths to close for this configuration: the list above, and the registration endpoint unless DCR is on. */
export function oauthDisabledPaths(config: OAuthConfig): string[] {
  if (!config.enabled) return [];
  return config.dcr.enabled
    ? OAUTH_DISABLED_PATHS
    : [...OAUTH_DISABLED_PATHS, "/oauth2/register"];
}

/** A string value of an unknown record, or undefined. */
function stringField(
  record: Record<string, unknown>,
  key: string,
): string | undefined {
  const value = record[key];
  return typeof value === "string" ? value : undefined;
}

/** The plugins of the authorization server; none when `CTXFLOW_OAUTH=off`. */
export function oauthPlugins(config: OAuthConfig, identity: OAuthIdentity) {
  if (!config.enabled) return [];
  const resources = [identity.mcpResource, identity.apiResource];
  return [
    // The key of the access tokens lives in `jwks`. The header with a JWT of the cookie session
    // that the plugin adds to `/get-session` is off: nothing may turn a session into a token.
    jwt({
      disableSettingJwtHeader: true,
      jwks: { keyPairConfig: { alg: OAUTH_JWT_ALG } },
    }),
    oauthProvider({
      loginPage: "/login",
      consentPage: OAUTH_CONSENT_PATH,
      // Plain OAuth (no `openid`): the server issues access and refresh tokens, no ID token.
      scopes: [...OAUTH_SCOPES],
      grantTypes: ["authorization_code", "refresh_token"],
      accessTokenExpiresIn: OAUTH_ACCESS_TOKEN_TTL,
      // A retried refresh (a lost response) gets the same answer for 30 seconds.
      refreshTokenReuseInterval: 30,
      resources,
      // The default is one read of `oauth_resource` per request on Workers (an instance per request).
      resourceSeedScope: "process",
      // A client registered by DCR or CIMD may ask for the two resources and nothing else.
      clientRegistrationDefaultResources: resources,
      clientRegistrationAllowedResources: resources,
      clientRegistrationDefaultScopes: [OAUTH_SCOPE_API],
      clientRegistrationAllowedScopes: [OAUTH_SCOPE_OFFLINE],
      // Native clients (Claude Code, Cursor) register a loopback redirect and send no application_type.
      clientRegistrationDefaultApplicationType: "infer",
      allowDynamicClientRegistration: config.dcr.enabled,
      // The limits of the registration are in the `before` hook (`limitDynamicRegistration`).
      allowUnauthenticatedClientRegistration: config.dcr.enabled,
      postLogin: {
        page: OAUTH_CONSENT_PATH,
        // A user of several organizations chooses one each time; the page sets it as the active
        // organization and continues.
        shouldRedirect: ({ user, isContinuation }) =>
          isContinuation
            ? Promise.resolve(false)
            : asApiError(() => needsOrganizationChoice(user.id)),
        // The consent, and so the token, belongs to the active organization of the session. The
        // plugin asks for it again when the consent is stored, so the organization chosen on the
        // page is the one that counts.
        consentReferenceId: ({ user, session }) =>
          asApiError(() =>
            consentOrganization(
              user.id,
              stringField(session, "activeOrganizationId"),
            ),
          ),
      },
      // The organization of the consent, read back on every request (`resolveOAuthContext`).
      customAccessTokenClaims: ({ referenceId }) => ({ org: referenceId }),
    }),
    ...(config.cimd.enabled
      ? [
          cimd({
            fetchClientMetadataResource,
            metadataProfile: "mcp-2026-07-28",
            ...(config.cimd.hosts.length === 0
              ? {}
              : {
                  isMetadataDocumentUrlAllowed: (clientIdUrl: string) =>
                    config.cimd.hosts.includes(new URL(clientIdUrl).hostname),
                }),
          }),
        ]
      : []),
  ];
}
