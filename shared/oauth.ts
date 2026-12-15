/**
 * Constants of the OAuth 2.1 authorization server that the server and the SPA share: the route
 * of the consent page, the scopes and how a client got registered.
 */

/** `value` without the slashes at its end (a loop: a regex on user input can run super-linear). */
export function stripTrailingSlashes(value: string): string {
  let end = value.length;
  while (end > 0 && value.charCodeAt(end - 1) === 47) end--;
  return value.slice(0, end);
}

/** SPA route of the consent page (and of the choice of the organization): `oauthProvider.consentPage`. */
export const OAUTH_CONSENT_PATH = "/oauth/consent";

/**
 * The one scope of the MCP server: read access to the exposed tools, all of them reads, as the user
 * with the role the user has now. The role comes from the membership, never from a scope.
 */
export const OAUTH_SCOPE_MCP = "mcp";
/** Scope that asks for a refresh token. */
export const OAUTH_SCOPE_OFFLINE = "offline_access";
export const OAUTH_SCOPES = [OAUTH_SCOPE_MCP, OAUTH_SCOPE_OFFLINE] as const;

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

/** What the consent page shows about the client of an authorization request and about the user. */
export interface ConsentClient {
  clientId: string;
  name: string;
  origin: OAuthClientOrigin;
  /** Host of the `client_id` URL of a CIMD client (the domain "Verified by domain" vouches for); null for any other. */
  host: string | null;
  /** False for a CIMD client with a redirect address outside the origin of its `client_id` (loopback aside): the domain does not vouch for it. True for any other client. */
  redirectsBound: boolean;
  /** False when the redirect address of the request is not one the client registered. */
  redirectUriRegistered: boolean;
  /** The organizations of the user, with the role of the user in each. */
  organizations: { id: string; name: string; role: string }[];
}

/** An app the user approved for an organization. */
export interface ConnectedApp {
  id: string;
  clientName: string;
  origin: OAuthClientOrigin;
  host: string | null;
  /** See `ConsentClient.redirectsBound`. */
  redirectsBound: boolean;
  organizationId: string | null;
  organizationName: string | null;
  /** ISO 8601 time of the approval. */
  approvedAt: string;
  /** ISO 8601 time of the newest refresh of the app (accurate to about 15 minutes); null when it never got a token. */
  lastUsedAt: string | null;
}
