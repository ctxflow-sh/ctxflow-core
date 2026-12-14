import { verifyJwsAccessToken } from "better-auth/oauth2";
import { unauthorized } from "../errors";
import {
  oauthIdentity,
  parseOAuthEnv,
  readAccessTokenClaims,
  type AccessTokenClaims,
  type OAuthIdentity,
} from "../oauth/oauth.rules";
import { publicBaseUrl, useAuth } from "./auth";

/** Whether this instance serves OAuth (`CTXFLOW_OAUTH`, on unless set to `off`). */
export function oauthEnabled(): boolean {
  return parseOAuthEnv(process.env).enabled;
}

/** The issuer and the protected resources of this instance. */
export function currentOAuthIdentity(): OAuthIdentity {
  return oauthIdentity(publicBaseUrl());
}

/** A JSON Web Token in the compact form: three base64url parts. */
const JWT_SHAPE = /^[\w-]+\.[\w-]+\.[\w-]+$/;

/** True for a bearer value that has the shape of a JWT, which is how an OAuth access token looks. */
export function looksLikeJwt(secret: string): boolean {
  return JWT_SHAPE.test(secret);
}

/** Key under which the verifier caches the signing keys (5 minutes, refetched when a `kid` is unknown). */
const JWKS_CACHE_KEY = {};

/** Codes of `jose` errors that mean the key set could not be read, not that the token is bad. */
const KEY_SET_ERRORS = new Set([
  "ERR_JWKS_TIMEOUT",
  "ERR_JWKS_INVALID",
  "ERR_JWKS_MULTIPLE_MATCHING_KEYS",
]);

/** True when `error` is a `jose` refusal of the token itself: bad signature, expired, wrong issuer or audience, unknown key. */
function isInvalidToken(error: unknown): boolean {
  if (typeof error !== "object" || error === null || !("code" in error)) {
    return false;
  }
  const { code } = error;
  return (
    typeof code === "string" &&
    code.startsWith("ERR_J") &&
    !KEY_SET_ERRORS.has(code)
  );
}

/**
 * The claims of an OAuth access token this server issued, or UNAUTHORIZED: signed with one of its
 * keys (read in process from the `jwks` table), type `at+jwt`, issued by this server (`iss`),
 * addressed to one of its two resources (`aud`: the MCP server or the REST API), not expired, with
 * an authorized party (`azp`) and an organization (`org`). Whether the grant is still alive and
 * what the user may do is checked after, on every request (`resolveOAuthContext`).
 */
export async function verifyAccessToken(
  token: string,
  identity: OAuthIdentity,
): Promise<AccessTokenClaims> {
  const auth = useAuth();
  try {
    const payload = await verifyJwsAccessToken(token, {
      jwksFetch: () => auth.api.getJwks(),
      jwksCacheKey: JWKS_CACHE_KEY,
      verifyOptions: {
        issuer: identity.issuer,
        audience: [identity.mcpResource, identity.apiResource],
        typ: "at+jwt",
        requiredClaims: ["azp", "sub", "exp"],
      },
    });
    const claims = readAccessTokenClaims(payload);
    if (claims === undefined) throw unauthorized();
    return claims;
  } catch (error) {
    if (isInvalidToken(error)) throw unauthorized();
    throw error;
  }
}
