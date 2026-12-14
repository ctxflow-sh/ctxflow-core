import { verifyJwsAccessToken } from "better-auth/oauth2";
import { OAUTH_JWT_ALG } from "#shared/oauth";
import { DomainError, domainError, unauthorized } from "../errors";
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

/** True when `error` says that the signing keys could not be read (they are ours, so the fault is ours). */
function isKeySetFailure(error: unknown): boolean {
  if (typeof error !== "object" || error === null) return false;
  if ("code" in error && typeof error.code === "string") {
    if (KEY_SET_ERRORS.has(error.code)) return true;
  }
  return error instanceof Error && error.message.includes("JWKS fetch failed");
}

/**
 * The claims of an OAuth access token this server issued, or UNAUTHORIZED: signed with one of its
 * keys (read in process from the `jwks` table) with the algorithm of the `jwt` plugin, type
 * `at+jwt`, issued by this server (`iss`), addressed to the resource that was called (`aud`, RFC 8707: a token for the MCP server is
 * refused on the REST API and the other way round), not expired, with an authorized party (`azp`) and an organization
 * (`org`). Whether the grant is still alive and what the user may do is checked after, on every
 * request (`resolveOAuthContext`). Any failure to read or check the token (malformed, forged,
 * expired) is a 401; only a key set that cannot be read is a 503 (UNAVAILABLE).
 */
export async function verifyAccessToken(
  token: string,
  audience: string,
): Promise<AccessTokenClaims> {
  const auth = useAuth();
  let keySetFailed = false;
  try {
    const payload = await verifyJwsAccessToken(token, {
      jwksFetch: async () => {
        try {
          return await auth.api.getJwks();
        } catch (error) {
          keySetFailed = true;
          throw error;
        }
      },
      jwksCacheKey: JWKS_CACHE_KEY,
      verifyOptions: {
        issuer: currentOAuthIdentity().issuer,
        audience,
        typ: "at+jwt",
        algorithms: [OAUTH_JWT_ALG],
        requiredClaims: ["azp", "sub", "exp"],
      },
    });
    const claims = readAccessTokenClaims(payload);
    if (claims === undefined) throw unauthorized();
    return claims;
  } catch (error) {
    if (error instanceof DomainError) throw error;
    if (keySetFailed || isKeySetFailure(error)) {
      throw domainError("UNAVAILABLE", "The signing keys cannot be read");
    }
    throw unauthorized();
  }
}
