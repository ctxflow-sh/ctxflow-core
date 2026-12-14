import {
  OAUTH_SCOPE_MCP,
  type ConnectedApp,
  type ConsentClient,
} from "#shared/oauth";
import { findMembership } from "../auth/auth.repo";
import { resolveMemberContext } from "../credentials/credentials.service";
import { forbidden, notFound, unauthorized } from "../errors";
import { log } from "../log";
import { deadlineReached } from "../utils/request-scope";
import type { TenantContext } from "../utils/tenant-context";
import * as repo from "./oauth.repo";
import {
  clientIdHost,
  clientOrigin,
  redirectUriRegistered,
  redirectsBoundToClientId,
  DCR_MAX_CLIENTS,
  DCR_MAX_PER_HOUR,
  type AccessTokenClaims,
} from "./oauth.rules";

const HOUR_MS = 60 * 60 * 1000;
const DAY_MS = 24 * HOUR_MS;

/**
 * The caller an OAuth access token stands for, checked against the database now, on every
 * request (the token itself is only a signed claim that lives 15 minutes):
 * - the token carries the scope of the API (FORBIDDEN otherwise);
 * - the consent of the user for this client in this organization still exists and its client is
 *   not disabled (UNAUTHORIZED otherwise: revoking the consent ends the access at once);
 * - the user is still a member of the organization, which is not deleted (FORBIDDEN otherwise);
 *   the role is the one of the membership now, never one stored in the token.
 */
export async function resolveOAuthContext(
  claims: AccessTokenClaims,
): Promise<TenantContext> {
  if (!claims.scopes.includes(OAUTH_SCOPE_MCP)) {
    throw forbidden("The token does not carry the scope of the API");
  }
  const scopes = await repo.findLiveConsentScopes(
    claims.userId,
    claims.clientId,
    claims.organizationId,
  );
  if (scopes === undefined || !scopes.includes(OAUTH_SCOPE_MCP)) {
    throw unauthorized();
  }
  return resolveMemberContext(claims.userId, claims.organizationId);
}

/**
 * Revokes a consent of the user: the access ends at the next request (the access token is checked
 * against the consent) and the refresh tokens of that client and organization are deleted, so no new
 * token can be issued. NOT_FOUND when the user has no such consent.
 */
export async function revokeConsent(
  userId: string,
  consentId: string,
): Promise<void> {
  if (!(await repo.deleteConsentWithRefreshTokens(userId, consentId))) {
    throw notFound();
  }
}

/**
 * Ends every OAuth grant of the user in an organization they left or were removed from: the
 * consents and the refresh and access tokens, so the access ends at the next request and joining
 * again needs a new approval.
 */
export function revokeOrganizationGrants(
  userId: string,
  organizationId: string,
): Promise<void> {
  return repo.deleteOrganizationGrants(userId, organizationId);
}

/**
 * The organization a consent binds to: the active organization of the session, as long as the
 * user is a live member of it. FORBIDDEN otherwise, which aborts the authorization (the consent
 * page makes the user choose an organization first).
 */
export async function consentOrganization(
  userId: string,
  activeOrganizationId: string | null | undefined,
): Promise<string> {
  if (activeOrganizationId === null || activeOrganizationId === undefined) {
    throw forbidden("Choose an organization before approving the app");
  }
  const membership = await findMembership(userId, activeOrganizationId);
  if (membership === undefined || membership.deleted) {
    throw forbidden("Not a member of the chosen organization");
  }
  return activeOrganizationId;
}

/**
 * What the consent page shows about the client of an authorization request: who it is and how it
 * registered, whether the redirect address is one it registered, and the organizations the user can
 * pick. NOT_FOUND when the client does not exist or is disabled.
 */
export async function consentClient(
  userId: string,
  clientId: string,
  redirectUri: string | undefined,
): Promise<ConsentClient> {
  const client = await repo.findActiveClient(clientId);
  if (client === undefined) throw notFound();
  const origin = clientOrigin(client);
  return {
    clientId: client.clientId,
    name: client.name ?? client.clientId,
    origin,
    host: clientIdHost(client.clientId, origin) ?? null,
    redirectsBound: redirectsBoundToClientId(
      client.clientId,
      origin,
      client.redirectUris,
    ),
    redirectUriRegistered:
      redirectUri === undefined ||
      redirectUriRegistered(client.redirectUris, redirectUri),
    organizations: await repo.listLiveMemberships(userId),
  };
}

/** The apps the user approved, newest first. */
export async function listConnectedApps(
  userId: string,
): Promise<ConnectedApp[]> {
  const rows = await repo.listConsents(userId);
  return rows.map((row) => ({
    id: row.id,
    clientName: row.name ?? row.clientId,
    origin: clientOrigin(row),
    host: clientIdHost(row.clientId, clientOrigin(row)) ?? null,
    redirectsBound: redirectsBoundToClientId(
      row.clientId,
      clientOrigin(row),
      row.redirectUris,
    ),
    organizationId: row.organizationId,
    organizationName: row.organizationName,
    approvedAt: row.createdAt.toISOString(),
    lastUsedAt: row.lastUsedAt?.toISOString() ?? null,
  }));
}

/** Whether the user must choose the organization of a new consent: they belong to more than one. */
export async function needsOrganizationChoice(
  userId: string,
): Promise<boolean> {
  return (await repo.countLiveOrganizations(userId)) > 1;
}

/**
 * Whether one more client may register itself now: fewer than `DCR_MAX_PER_HOUR` in the last hour
 * and fewer than `DCR_MAX_CLIENTS` alive. The count comes from the database, not from memory, so
 * it holds on every instance (the rate limit of Better Auth does not on Workers).
 */
export async function dynamicRegistrationRoom(
  now = new Date(),
): Promise<boolean> {
  const recent = await repo.countDynamicClients(
    new Date(now.getTime() - HOUR_MS),
  );
  if (recent >= DCR_MAX_PER_HOUR) return false;
  return (await repo.countDynamicClients()) < DCR_MAX_CLIENTS;
}

/** What one run of the auth sweep deleted. */
export interface OAuthSweepResult {
  verifications: number;
  refreshTokens: number;
  accessTokens: number;
  assertions: number;
  clients: number;
}

const BATCH = 500;
/** Most batches of one run: the cron runs every minute and takes the rest next time. */
const MAX_BATCHES = 20;
/** Days an expired refresh token is kept (it still tells a replay from an unknown token). */
const REFRESH_GRACE_DAYS = 7;

/**
 * Deletes, in batches, what the OAuth server leaves behind: expired authorization codes and links
 * (`verification`), expired access tokens, refresh tokens expired for over a week, spent client
 * assertions, and the clients that registered themselves (CIMD, DCR) and went `idleDays` without
 * a consent or a token. Stops when a batch is not full or the time of the run is spent.
 */
export async function sweepOAuth(
  idleDays: number,
  now = new Date(),
): Promise<OAuthSweepResult> {
  const total: OAuthSweepResult = {
    verifications: 0,
    refreshTokens: 0,
    accessTokens: 0,
    assertions: 0,
    clients: 0,
  };
  for (let i = 0; i < MAX_BATCHES && !deadlineReached(); i++) {
    const expired = await repo.deleteExpiredAuthRows(
      now,
      REFRESH_GRACE_DAYS * DAY_MS,
      BATCH,
    );
    const clients = await repo.deleteIdleSelfRegisteredClients(
      new Date(now.getTime() - idleDays * DAY_MS),
      BATCH,
    );
    total.verifications += expired.verifications;
    total.refreshTokens += expired.refreshTokens;
    total.accessTokens += expired.accessTokens;
    total.assertions += expired.assertions;
    total.clients += clients;
    const full = Math.max(...Object.values(expired), clients) >= BATCH;
    if (!full) break;
  }
  if (Object.values(total).some((n) => n > 0))
    log.info("oauth.sweep", { ...total });
  return total;
}
