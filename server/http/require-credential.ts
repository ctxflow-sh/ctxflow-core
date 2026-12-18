import { getRequestHeader, getRequestURL, setResponseHeader } from "h3";
import type { H3Event } from "h3";
import { CREDENTIAL_PREFIXES, type CredentialKind } from "#shared/credentials";
import {
  assertDatabaseReachable,
  consumeKeyRate,
  resolveCredentialContext,
} from "../credentials/credentials.service";
import { DomainError, domainError, unauthorized } from "../errors";
import { kickDue } from "../jobs/jobs.service";
import { resolveOAuthContext } from "../oauth/oauth.service";
import type { TenantContext } from "../utils/tenant-context";
import { useAuth } from "./auth";
import {
  currentOAuthIdentity,
  looksLikeJwt,
  oauthEnabled,
  verifyAccessToken,
} from "./oauth-token";

/** Path of the MCP server, the only route that takes an OAuth token. */
export const MCP_PATH = "/api/v1/mcp";

/** A credential found in the `Authorization` header, before it is checked: a key, or an OAuth access token. */
export interface PresentedCredential {
  kind: CredentialKind | "oauth";
  secret: string;
}

/**
 * The credential of `Authorization: Bearer <secret>`: a service key or personal token by its prefix,
 * else an OAuth access token by its shape (a JWT) while OAuth is on. Undefined for no header,
 * another scheme, or another kind of secret (an ingest key `ctx_...` is not one of these: it never
 * opens `/api/v1`, and the request is treated as having no credential of ours).
 */
export function presentedCredential(
  event: H3Event,
): PresentedCredential | undefined {
  const secret = /^Bearer +(\S+)$/i.exec(
    getRequestHeader(event, "authorization") ?? "",
  )?.[1];
  if (secret === undefined) return undefined;
  if (secret.startsWith(CREDENTIAL_PREFIXES.service)) {
    return { kind: "service", secret };
  }
  if (secret.startsWith(CREDENTIAL_PREFIXES.personal)) {
    return { kind: "personal", secret };
  }
  if (looksLikeJwt(secret) && oauthEnabled()) return { kind: "oauth", secret };
  return undefined;
}

/**
 * The `WWW-Authenticate` challenge of a 401. On the MCP server it names the document that says
 * where to authorize (RFC 9728 section 5.1), and adds `error` when a token was sent and refused
 * (RFC 6750). The REST API takes keys only, so its challenge names no OAuth document.
 */
export function bearerChallenge(
  pathname: string,
  invalidToken: boolean,
): string {
  const error = invalidToken ? 'error="invalid_token"' : "";
  if (!oauthEnabled() || pathname !== MCP_PATH) {
    return error === "" ? "Bearer" : `Bearer ${error}`;
  }
  const { mcpResource } = currentOAuthIdentity();
  const metadata = `${new URL(mcpResource).origin}/.well-known/oauth-protected-resource${MCP_PATH}`;
  const parts = [`resource_metadata="${metadata}"`, error];
  return `Bearer ${parts.filter((part) => part !== "").join(", ")}`;
}

/**
 * The caller that a credential stands for, or a `DomainError`: UNAUTHORIZED (with `WWW-Authenticate`)
 * for a key that is unknown, revoked, expired or whose owner or organization is gone or deleted, or an OAuth token that is
 * invalid or whose consent was revoked; FORBIDDEN when the project or membership no longer
 * allows access (a key of a deleted organization is 401). For a key the plugin checks it (enabled,
 * not expired) and records its use; for an OAuth token the signature and claims are
 * checked here; the rest is checked on every request (`resolveCredentialContext`,
 * `resolveOAuthContext`).
 */
export async function requireCredential(
  event: H3Event,
  presented: PresentedCredential,
): Promise<TenantContext> {
  try {
    if (presented.kind === "oauth") {
      // An OAuth token is valid on the MCP server only (RFC 8707: its audience).
      if (getRequestURL(event).pathname !== MCP_PATH) throw unauthorized();
      const claims = await verifyAccessToken(
        presented.secret,
        currentOAuthIdentity().mcpResource,
      );
      const context = await resolveOAuthContext(claims);
      kickDue();
      return context;
    }
    const verified = await useAuth().api.verifyApiKey({
      // The kind picks the configuration: a service key cannot pass as a personal token.
      body: { key: presented.secret, configId: presented.kind },
    });
    const key = verified.valid ? verified.key : null;
    if (key === null) {
      await assertDatabaseReachable();
      throw unauthorized();
    }
    // Only a key that is valid counts: a dead one stays 401. Before the owner is resolved, so a
    // client that loops on a key whose organization is gone is limited too.
    const limited = await consumeKeyRate(key.id);
    if (limited !== undefined) {
      setResponseHeader(event, "retry-after", limited.retryAfterSeconds);
      throw domainError("RATE_LIMITED", "Too many requests for this key");
    }
    const context = await resolveCredentialContext({
      kind: presented.kind,
      id: key.id,
      referenceId: key.referenceId,
      metadata: key.metadata,
    });
    kickDue();
    return context;
  } catch (error) {
    if (error instanceof DomainError && error.code === "UNAUTHORIZED") {
      setResponseHeader(
        event,
        "www-authenticate",
        bearerChallenge(
          getRequestURL(event).pathname,
          presented.kind === "oauth",
        ),
      );
    }
    throw error;
  }
}
