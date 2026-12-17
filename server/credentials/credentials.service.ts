import {
  API_KEY_RATE_LIMIT,
  type CreatePersonalToken,
  type CreateServiceKey,
  type CredentialKind,
  PERSONAL_TOKEN_MAX_DAYS,
} from "#shared/credentials";
import { parseOrgRole } from "#shared/access";
import { findMembership } from "../auth/auth.repo";
import { DomainError, forbidden, notFound, unauthorized } from "../errors";
import { assertProjectLive } from "../environments/environments.repo";
import { withTenant } from "../utils/tenant";
import { requireUserId, type TenantContext } from "../utils/tenant-context";
import * as repo from "./credentials.repo";
import {
  assertRoleCeiling,
  parsePersonalMetadata,
  parseServiceKeyMaxDays,
  parseServiceMetadata,
  resolveExpiryDays,
  secondsToWindowEnd,
  type CredentialRow,
  type PersonalTokenMetadata,
  type ServiceKeyMetadata,
} from "./credentials.rules";

export type { CredentialRow } from "./credentials.rules";

/** What the issuer needs to mint one key. */
interface KeyRequest {
  kind: CredentialKind;
  /** The user on whose behalf the key is minted. */
  userId: string;
  /** The organization that owns a service key; unused for a personal token (the user owns it). */
  organizationId: string;
  name: string;
  /** Seconds until it expires. */
  expiresInSeconds: number;
  metadata: ServiceKeyMetadata | PersonalTokenMetadata;
}

/** A key just minted: its id and the secret, which exists nowhere else. */
interface IssuedKey {
  id: string;
  secret: string;
}

/**
 * Mints a key (generates the secret, stores its hash). The generation belongs to Better Auth's
 * api-key plugin, which only transport may call (`server/http/credential-issuer.ts`), so the
 * procedure hands the service this port.
 */
export interface KeyIssuer {
  issue(request: KeyRequest): Promise<IssuedKey>;
}

/** A credential row with the secret it was minted with. */
export interface CreatedCredential {
  row: CredentialRow;
  secret: string;
}

const SECONDS_PER_DAY = 86_400;

async function mint(
  issuer: KeyIssuer,
  request: KeyRequest,
  referenceId: string,
): Promise<CreatedCredential> {
  const { id, secret } = await issuer.issue(request);
  const row = await repo.findOwned(request.kind, referenceId, id);
  if (!row) throw notFound("Key not found");
  return { row, secret };
}

/** The service keys of the organization, newest first (revoked and expired ones included). */
export function listServiceKeys(ctx: TenantContext): Promise<CredentialRow[]> {
  return repo.listOwned("service", ctx.tenantId);
}

/**
 * Creates a service key owned by the organization. The role may not exceed the creator's, a
 * `projectId` must be a live project of the organization, and the expiry follows the policy:
 * at most `CTXFLOW_SERVICE_KEY_MAX_DAYS` (90 days by default), which is also the default.
 */
export async function createServiceKey(
  ctx: TenantContext,
  input: CreateServiceKey,
  issuer: KeyIssuer,
): Promise<CreatedCredential> {
  const userId = requireUserId(ctx);
  assertRoleCeiling(ctx.role, input.role);
  const days = resolveExpiryDays(
    "service",
    input.expiresInDays,
    parseServiceKeyMaxDays(process.env.CTXFLOW_SERVICE_KEY_MAX_DAYS),
  );
  const { projectId } = input;
  if (projectId !== undefined) {
    await withTenant(ctx, (uow) =>
      assertProjectLive(uow, ctx.tenantId, projectId),
    );
  }
  return mint(
    issuer,
    {
      kind: "service",
      userId,
      organizationId: ctx.tenantId,
      name: input.name,
      expiresInSeconds: days * SECONDS_PER_DAY,
      metadata: {
        role: input.role,
        ...(projectId === undefined ? {} : { projectId }),
        createdBy: userId,
      },
    },
    ctx.tenantId,
  );
}

/** Revokes a service key of the organization, whoever created it (even a user who left); 404 for another organization's key. */
export async function revokeServiceKey(
  ctx: TenantContext,
  keyId: string,
): Promise<CredentialRow> {
  const row = await repo.disableOwned("service", ctx.tenantId, keyId);
  if (!row) throw notFound("Key not found");
  return row;
}

/** Deletes a service key that was never handed out, only to compensate a failed creation (no endpoint); no error when it is gone. */
export async function deleteServiceKey(
  ctx: TenantContext,
  keyId: string,
): Promise<void> {
  await repo.deleteOwned("service", ctx.tenantId, keyId);
}

/** The personal tokens of the user, in every organization, newest first. */
export function listPersonalTokens(userId: string): Promise<CredentialRow[]> {
  return repo.listOwned("personal", userId);
}

/** Creates a personal token of the user, fixed to the organization of `ctx`; it must expire in at most a year. */
export function createPersonalToken(
  ctx: TenantContext,
  input: CreatePersonalToken,
  issuer: KeyIssuer,
): Promise<CreatedCredential> {
  const userId = requireUserId(ctx);
  const days = resolveExpiryDays(
    "personal",
    input.expiresInDays,
    PERSONAL_TOKEN_MAX_DAYS,
  );
  return mint(
    issuer,
    {
      kind: "personal",
      userId,
      organizationId: ctx.tenantId,
      name: input.name,
      expiresInSeconds: days * SECONDS_PER_DAY,
      metadata: { organizationId: ctx.tenantId },
    },
    userId,
  );
}

/** Revokes a personal token of the user; 404 for a token of another user. */
export async function revokePersonalToken(
  userId: string,
  keyId: string,
): Promise<CredentialRow> {
  const row = await repo.disableOwned("personal", userId, keyId);
  if (!row) throw notFound("Token not found");
  return row;
}

/** A key the plugin verified (enabled, not expired), as far as the use case needs it. */
export interface VerifiedCredential {
  kind: CredentialKind;
  /** The id of the key. */
  id: string;
  /** The organization (service key) or the user (personal token) that owns it. */
  referenceId: string;
  /** The metadata as the plugin returned it. */
  metadata: unknown;
}

/**
 * The caller a verified key stands for, checked against the database now, on every request:
 * - service key: the organization exists and is not deleted (else 401, as a revoked key), and a key limited to a project still
 *   has that live project in the organization. The role is the one fixed in the key.
 * - personal token: the organization of the token exists and is not deleted (else 401), and the
 *   user is still a member of it. The role is read from the membership now, never from the token.
 * UNAUTHORIZED when the key is not usable at all (unreadable metadata, its organization is gone);
 * FORBIDDEN when it is valid but what it points to no longer allows access.
 */
export async function resolveCredentialContext(
  credential: VerifiedCredential,
): Promise<TenantContext> {
  if (credential.kind === "service") {
    const metadata = parseServiceMetadata(credential.metadata);
    if (metadata === null) throw unauthorized();
    const tenantId = credential.referenceId;
    const organization = await repo.findOrganizationState(tenantId);
    if (organization === undefined || organization.deleted) {
      throw unauthorized();
    }
    const { projectId } = metadata;
    if (projectId !== undefined) {
      await withTenant({ tenantId }, (uow) =>
        assertProjectLive(uow, tenantId, projectId),
      ).catch((error: unknown) => {
        if (error instanceof DomainError && error.code === "NOT_FOUND") {
          throw forbidden("The project of this key no longer exists");
        }
        throw error;
      });
    }
    return {
      actor: { kind: "service", tokenId: credential.id },
      tenantId,
      role: metadata.role,
      ...(projectId === undefined ? {} : { projectId }),
    };
  }
  const metadata = parsePersonalMetadata(credential.metadata);
  if (metadata === null) throw unauthorized();
  const organization = await repo.findOrganizationState(
    metadata.organizationId,
  );
  if (organization === undefined || organization.deleted) {
    throw unauthorized();
  }
  return resolveMemberContext(credential.referenceId, metadata.organizationId);
}

/**
 * The context of `userId` acting in `tenantId`, with the role read now from the membership: 403
 * when the user is no longer a member or the organization was deleted. Shared by the credentials
 * that stand for a user (a personal token, an OAuth access token).
 */
export async function resolveMemberContext(
  userId: string,
  tenantId: string,
): Promise<TenantContext> {
  const membership = await findMembership(userId, tenantId);
  if (membership === undefined) {
    throw forbidden("Not a member of the organization of this token");
  }
  if (membership.deleted) throw forbidden("This organization was deleted");
  const role = parseOrgRole(membership.role);
  if (role === null) throw forbidden();
  return { actor: { kind: "user", userId }, tenantId, role };
}

/** Throws the database error when it is unreachable (Better Auth reports it as an invalid key). */
export function assertDatabaseReachable(): Promise<void> {
  return repo.probeDatabase();
}

/**
 * Counts a request of a key against `API_KEY_RATE_LIMIT`. Undefined when it is allowed; otherwise
 * the `Retry-After` seconds: the time to the end of the current window, an upper bound for the
 * estimate to start falling (it may need a little longer when the previous window was full).
 */
export async function consumeKeyRate(
  keyId: string,
  nowMs: number = Date.now(),
): Promise<{ retryAfterSeconds: number } | undefined> {
  const { windowSeconds, maxRequests } = API_KEY_RATE_LIMIT;
  if (await repo.consumeRate(keyId, windowSeconds, maxRequests)) {
    return undefined;
  }
  return { retryAfterSeconds: secondsToWindowEnd(nowMs, windowSeconds) };
}
