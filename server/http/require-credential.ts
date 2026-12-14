import { getRequestHeader, setResponseHeader } from "h3";
import type { H3Event } from "h3";
import { CREDENTIAL_PREFIXES, type CredentialKind } from "#shared/credentials";
import {
  consumeKeyRate,
  resolveCredentialContext,
} from "../credentials/credentials.service";
import { DomainError, domainError, unauthorized } from "../errors";
import type { TenantContext } from "../utils/tenant-context";
import { useAuth } from "./auth";

/** A key found in the `Authorization` header, before it is checked. */
export interface PresentedCredential {
  kind: CredentialKind;
  secret: string;
}

/**
 * The service key or personal token of `Authorization: Bearer <key>`, by its prefix. Undefined for
 * no header, another scheme, or another kind of key (an ingest key `ctx_...` is not one of these:
 * it never opens `/api/v1`, and the request is treated as having no credential of ours).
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
  return undefined;
}

/**
 * The caller that a key stands for, or a `DomainError`: UNAUTHORIZED (with `WWW-Authenticate:
 * Bearer`) for a key that is unknown, revoked, expired or whose owner is gone; RATE_LIMITED (with
 * `Retry-After`) for a valid key past its rate limit (`API_KEY_RATE_LIMIT`, our own counter); FORBIDDEN when the
 * key is valid but its organization, project or membership no longer allows access. The plugin
 * checks the key (enabled, not expired) and records its use; the rate limit follows; the rest is checked here on every
 * request (`resolveCredentialContext`).
 */
export async function requireCredential(
  event: H3Event,
  presented: PresentedCredential,
): Promise<TenantContext> {
  try {
    const verified = await useAuth().api.verifyApiKey({
      // The kind picks the configuration: a service key cannot pass as a personal token.
      body: { key: presented.secret, configId: presented.kind },
    });
    const key = verified.valid ? verified.key : null;
    if (key === null) throw unauthorized();
    // Only a key that is valid counts: a dead one stays 401. Before the owner is resolved, so a
    // client that loops on a key whose organization is gone is limited too.
    const limited = await consumeKeyRate(key.id);
    if (limited !== undefined) {
      setResponseHeader(event, "retry-after", limited.retryAfterSeconds);
      throw domainError("RATE_LIMITED", "Too many requests for this key");
    }
    return await resolveCredentialContext({
      kind: presented.kind,
      id: key.id,
      referenceId: key.referenceId,
      metadata: key.metadata,
    });
  } catch (error) {
    if (error instanceof DomainError && error.code === "UNAUTHORIZED") {
      setResponseHeader(event, "www-authenticate", "Bearer");
    }
    throw error;
  }
}
