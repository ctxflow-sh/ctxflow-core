/**
 * Constants of the OAuth 2.1 authorization server that the server and the SPA share: the route
 * of the consent page, the scopes and how a client got registered.
 */

/** SPA route of the consent page (and of the choice of the organization): `oauthProvider.consentPage`. */
/** `value` without the slashes at its end (a loop: a regex on user input can run super-linear). */
export function stripTrailingSlashes(value: string): string {
  let end = value.length;
  while (end > 0 && value.charCodeAt(end - 1) === 47) end--;
  return value.slice(0, end);
}

export const OAUTH_CONSENT_PATH = "/oauth/consent";

/**
 * The one scope of the API: the token acts as the user, with the role the user has now, on the public
 * procedures of `/api/v1` and `/api/v1/mcp`, writes included. The role comes from the membership, never from a scope.
 */
export const OAUTH_SCOPE_API = "api";
/** Scope that asks for a refresh token. */
export const OAUTH_SCOPE_OFFLINE = "offline_access";
export const OAUTH_SCOPES = [OAUTH_SCOPE_API, OAUTH_SCOPE_OFFLINE] as const;

/** Signing algorithm of the access tokens (the `jwt` plugin key pair), pinned when they are verified. */
export const OAUTH_JWT_ALG = "EdDSA";

/** Life of an access token, in seconds. */
export const OAUTH_ACCESS_TOKEN_TTL = 15 * 60;

/**
 * How a client was registered, which the consent page shows as a badge:
 * - `cimd`: its `client_id` is a URL whose host published the metadata ("Verified by domain").
 * - `cli`: an operator created it with `pnpm oauth:client add` ("Registered by your administrator").
 * - `dcr`: it registered itself (RFC 7591), anyone could ("Unverified app").
 */
export type OAuthClientOrigin = "cimd" | "cli" | "dcr";
