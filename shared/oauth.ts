/** SPA route of the consent page (and of the choice of the organization): `oauthProvider.consentPage`. */
export const OAUTH_CONSENT_PATH = "/oauth/consent";

/**
 * How a client was registered, which the consent page shows as a badge:
 * - `cimd`: its `client_id` is a URL whose host published the metadata ("Verified by domain").
 * - `cli`: an operator created it with `ctxflow oauth-client add` ("Registered by your administrator").
 * - `dcr`: it registered itself (RFC 7591), anyone could ("Unverified app").
 * - `builtin`: the server created it, the command line client ("Built into ctxflow").
 */
export type OAuthClientOrigin = "cimd" | "cli" | "dcr" | "builtin";
