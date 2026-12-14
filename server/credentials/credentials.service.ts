import type {
  CreatePersonalToken,
  CreateServiceKey,
  CredentialKind,
} from "#shared/credentials";
import { notFound } from "../errors";
import { assertProjectLive } from "../environments/environments.repo";
import { withTenant } from "../utils/tenant";
import type { TenantContext } from "../utils/tenant-context";
import * as repo from "./credentials.repo";
import {
  assertRoleCeiling,
  parseServiceKeyMaxDays,
  resolveExpiryDays,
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
  /** Seconds until it expires; null for never. */
  expiresInSeconds: number | null;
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
 * `projectId` must be a live project of the organization, and the expiry follows the policy
 * (`CTXFLOW_SERVICE_KEY_MAX_DAYS`).
 */
export async function createServiceKey(
  ctx: TenantContext,
  input: CreateServiceKey,
  issuer: KeyIssuer,
): Promise<CreatedCredential> {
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
      userId: ctx.userId,
      organizationId: ctx.tenantId,
      name: input.name,
      expiresInSeconds: days === null ? null : days * SECONDS_PER_DAY,
      metadata: {
        role: input.role,
        ...(projectId === undefined ? {} : { projectId }),
        createdBy: ctx.userId,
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
  const days = resolveExpiryDays("personal", input.expiresInDays, undefined);
  return mint(
    issuer,
    {
      kind: "personal",
      userId: ctx.userId,
      organizationId: ctx.tenantId,
      name: input.name,
      expiresInSeconds: days === null ? null : days * SECONDS_PER_DAY,
      metadata: { organizationId: ctx.tenantId },
    },
    ctx.userId,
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
