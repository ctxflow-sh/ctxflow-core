import { randomBytes, randomUUID } from "node:crypto";
import {
  and,
  asc,
  count,
  desc,
  eq,
  gt,
  inArray,
  isNotNull,
  isNull,
  lt,
  or,
  sql,
} from "drizzle-orm";
import { drizzle, type PostgresJsDatabase } from "drizzle-orm/postgres-js";
import postgres from "postgres";
import * as schema from "../db/schema";
import {
  member,
  oauthAccessToken,
  oauthClient,
  oauthClientAssertion,
  oauthClientResource,
  oauthConsent,
  oauthRefreshToken,
  oauthResource,
  organization,
  verification,
} from "../db/schema";
import { useDb } from "../utils/db";

/** A live consent: the scopes the user approved for a client in an organization. */
export async function findLiveConsentScopes(
  userId: string,
  clientId: string,
  organizationId: string,
): Promise<readonly string[] | undefined> {
  const [row] = await useDb()
    .select({ scopes: oauthConsent.scopes })
    .from(oauthConsent)
    .innerJoin(oauthClient, eq(oauthClient.clientId, oauthConsent.clientId))
    .where(
      and(
        eq(oauthConsent.userId, userId),
        eq(oauthConsent.clientId, clientId),
        eq(oauthConsent.referenceId, organizationId),
        or(isNull(oauthClient.disabled), eq(oauthClient.disabled, false)),
      ),
    );
  return row?.scopes;
}

/**
 * Deletes the consent `consentId` of `userId`, and the refresh tokens of that user, client and
 * organization, in one transaction (the opaque access tokens go with their refresh token). False
 * when the user has no such consent.
 */
export async function deleteConsentWithRefreshTokens(
  userId: string,
  consentId: string,
): Promise<boolean> {
  return useDb().transaction(async (tx) => {
    const [consent] = await tx
      .delete(oauthConsent)
      .where(
        and(eq(oauthConsent.id, consentId), eq(oauthConsent.userId, userId)),
      )
      .returning({
        clientId: oauthConsent.clientId,
        referenceId: oauthConsent.referenceId,
      });
    if (consent === undefined) return false;
    await tx
      .delete(oauthRefreshToken)
      .where(
        and(
          eq(oauthRefreshToken.userId, userId),
          eq(oauthRefreshToken.clientId, consent.clientId),
          consent.referenceId === null
            ? isNull(oauthRefreshToken.referenceId)
            : eq(oauthRefreshToken.referenceId, consent.referenceId),
        ),
      );
    return true;
  });
}

/**
 * Deletes every consent, refresh token and access token of `userId` for `organizationId`, for all
 * clients, in one transaction. Used when the user stops being a member: joining again needs a new
 * approval. Narrowed by user first (`oauthConsent_userId_idx`, `oauthAccessToken_userId_idx`).
 */
export async function deleteOrganizationGrants(
  userId: string,
  organizationId: string,
): Promise<void> {
  await useDb().transaction(async (tx) => {
    await tx
      .delete(oauthConsent)
      .where(
        and(
          eq(oauthConsent.userId, userId),
          eq(oauthConsent.referenceId, organizationId),
        ),
      );
    await tx
      .delete(oauthRefreshToken)
      .where(
        and(
          eq(oauthRefreshToken.userId, userId),
          eq(oauthRefreshToken.referenceId, organizationId),
        ),
      );
    await tx
      .delete(oauthAccessToken)
      .where(
        and(
          eq(oauthAccessToken.userId, userId),
          eq(oauthAccessToken.referenceId, organizationId),
        ),
      );
  });
}

/** A client as the consent page and the connected apps list need it. */
export interface ClientSummary {
  clientId: string;
  name: string | null;
  clientDiscoveryId: string | null;
  metadata: unknown;
  redirectUris: string[];
}

/** The client `clientId`, or undefined when there is none or it is disabled. */
export async function findActiveClient(
  clientId: string,
): Promise<ClientSummary | undefined> {
  const [row] = await useDb()
    .select({
      clientId: oauthClient.clientId,
      name: oauthClient.name,
      clientDiscoveryId: oauthClient.clientDiscoveryId,
      metadata: oauthClient.metadata,
      redirectUris: oauthClient.redirectUris,
    })
    .from(oauthClient)
    .where(
      and(
        eq(oauthClient.clientId, clientId),
        or(isNull(oauthClient.disabled), eq(oauthClient.disabled, false)),
      ),
    );
  return row;
}

/** The organizations of the user that are not marked deleted, with the role of the user in each. */
export async function listLiveMemberships(
  userId: string,
): Promise<{ id: string; name: string; role: string }[]> {
  return useDb()
    .select({
      id: organization.id,
      name: organization.name,
      role: member.role,
    })
    .from(member)
    .innerJoin(organization, eq(organization.id, member.organizationId))
    .where(
      and(
        eq(member.userId, userId),
        sql`not ctxflow_organization_deleted(${member.organizationId})`,
      ),
    )
    .orderBy(asc(organization.name));
}

/** A consent of a user with its client and organization. */
export interface ConsentRow extends ClientSummary {
  id: string;
  organizationId: string | null;
  organizationName: string | null;
  createdAt: Date;
  /** When the newest refresh token of this consent was issued; null when none was. */
  lastUsedAt: Date | null;
}

/**
 * The consents of `userId`, newest first, with their client and organization (an organization marked
 * deleted is left out). `lastUsedAt` is the issue time of the newest refresh token of the same user,
 * client and organization: an app that is in use refreshes its 15 minute access token, so the value
 * is accurate to about 15 minutes. It is not stored anywhere else; access tokens are not recorded.
 * The consents are narrowed by user first (`oauthConsent_userId_idx`); the subquery is narrowed by
 * user and client through the indexes of `oauth_refresh_token`, once per consent of that user.
 */
export async function listConsents(userId: string): Promise<ConsentRow[]> {
  return useDb()
    .select({
      id: oauthConsent.id,
      clientId: oauthClient.clientId,
      name: oauthClient.name,
      clientDiscoveryId: oauthClient.clientDiscoveryId,
      metadata: oauthClient.metadata,
      redirectUris: oauthClient.redirectUris,
      organizationId: oauthConsent.referenceId,
      organizationName: organization.name,
      createdAt: oauthConsent.createdAt,
      lastUsedAt:
        sql<Date | null>`(select max(${oauthRefreshToken.createdAt}) from ${oauthRefreshToken} where ${oauthRefreshToken.userId} = ${oauthConsent.userId} and ${oauthRefreshToken.clientId} = ${oauthConsent.clientId} and ${oauthRefreshToken.referenceId} is not distinct from ${oauthConsent.referenceId})`.mapWith(
          (value) => (value === null ? null : new Date(String(value))),
        ),
    })
    .from(oauthConsent)
    .innerJoin(oauthClient, eq(oauthClient.clientId, oauthConsent.clientId))
    .leftJoin(organization, eq(organization.id, oauthConsent.referenceId))
    .where(
      and(
        eq(oauthConsent.userId, userId),
        or(
          isNull(oauthConsent.referenceId),
          sql`not ctxflow_organization_deleted(${oauthConsent.referenceId})`,
        ),
      ),
    )
    .orderBy(desc(oauthConsent.createdAt));
}

/** How many organizations of the user are not marked deleted (the consent page asks for a choice above one). */
export async function countLiveOrganizations(userId: string): Promise<number> {
  const [row] = await useDb()
    .select({ n: count() })
    .from(member)
    .where(
      and(
        eq(member.userId, userId),
        sql`not ctxflow_organization_deleted(${member.organizationId})`,
      ),
    );
  return row?.n ?? 0;
}

/** Condition of a client that registered itself by DCR: no discovery id and not marked as a client of the CLI. */
const dynamicallyRegistered = and(
  isNull(oauthClient.clientDiscoveryId),
  sql`${oauthClient.metadata}->>'registration' is distinct from 'cli'`,
);

/** Clients that registered themselves (DCR) created since `since`, or all of them when `since` is undefined. */
export async function countDynamicClients(since?: Date): Promise<number> {
  const [row] = await useDb()
    .select({ n: count() })
    .from(oauthClient)
    .where(
      and(
        dynamicallyRegistered,
        since === undefined ? undefined : gt(oauthClient.createdAt, since),
      ),
    );
  return row?.n ?? 0;
}

/** Condition of a client that registered itself: discovered by CIMD or registered by DCR. */
const selfRegistered = or(
  isNotNull(oauthClient.clientDiscoveryId),
  dynamicallyRegistered,
);

/**
 * Deletes up to `limit` rows of each table whose expiry passed (one batch of the auth sweep) and
 * returns how many it deleted. Every statement picks its rows through the index of its expiry
 * column (`verification`, `oauth_refresh_token`, `oauth_client_assertion`).
 */
export async function deleteExpiredAuthRows(
  now: Date,
  refreshGraceMs: number,
  limit: number,
): Promise<{
  verifications: number;
  refreshTokens: number;
  accessTokens: number;
  assertions: number;
}> {
  const db = useDb();
  const verifications = await db
    .delete(verification)
    .where(
      inArray(
        verification.id,
        db
          .select({ id: verification.id })
          .from(verification)
          .where(lt(verification.expiresAt, now))
          .limit(limit),
      ),
    )
    .returning({ id: verification.id });
  const refreshTokens = await db
    .delete(oauthRefreshToken)
    .where(
      inArray(
        oauthRefreshToken.id,
        db
          .select({ id: oauthRefreshToken.id })
          .from(oauthRefreshToken)
          .where(
            lt(
              oauthRefreshToken.expiresAt,
              new Date(now.getTime() - refreshGraceMs),
            ),
          )
          .limit(limit),
      ),
    )
    .returning({ id: oauthRefreshToken.id });
  const accessTokens = await db
    .delete(oauthAccessToken)
    .where(
      inArray(
        oauthAccessToken.id,
        db
          .select({ id: oauthAccessToken.id })
          .from(oauthAccessToken)
          .where(lt(oauthAccessToken.expiresAt, now))
          .limit(limit),
      ),
    )
    .returning({ id: oauthAccessToken.id });
  const assertions = await db
    .delete(oauthClientAssertion)
    .where(
      inArray(
        oauthClientAssertion.id,
        db
          .select({ id: oauthClientAssertion.id })
          .from(oauthClientAssertion)
          .where(lt(oauthClientAssertion.expiresAt, now))
          .limit(limit),
      ),
    )
    .returning({ id: oauthClientAssertion.id });
  return {
    verifications: verifications.length,
    refreshTokens: refreshTokens.length,
    accessTokens: accessTokens.length,
    assertions: assertions.length,
  };
}

/**
 * Deletes up to `limit` clients that registered themselves (CIMD or DCR) and had no activity
 * since `cutoff`: created before it, no consent approved or renewed after it, no refresh token
 * issued after it. Their consents and tokens go with them (cascade). A client of the CLI is never
 * touched.
 */
export async function deleteIdleSelfRegisteredClients(
  cutoff: Date,
  limit: number,
): Promise<number> {
  const db = useDb();
  // A raw Date does not go through a `sql` template: the driver wants a string.
  const cutoffIso = cutoff.toISOString();
  const idle = db
    .select({ id: oauthClient.id })
    .from(oauthClient)
    .where(
      and(
        selfRegistered,
        lt(oauthClient.createdAt, cutoff),
        sql`not exists (select 1 from ${oauthConsent} where ${oauthConsent.clientId} = ${oauthClient.clientId} and ${oauthConsent.updatedAt} >= ${cutoffIso}::timestamptz)`,
        sql`not exists (select 1 from ${oauthRefreshToken} where ${oauthRefreshToken.clientId} = ${oauthClient.clientId} and ${oauthRefreshToken.createdAt} >= ${cutoffIso}::timestamptz)`,
      ),
    )
    .limit(limit);
  const rows = await db
    .delete(oauthClient)
    .where(inArray(oauthClient.id, idle))
    .returning({ id: oauthClient.id });
  return rows.length;
}

/** A client of the CLI listing. */
interface ClientRow {
  clientId: string;
  /** Set for a client discovered by CIMD. */
  clientDiscoveryId: string | null;
  metadata: unknown;
  name: string | null;
  disabled: boolean;
  confidential: boolean;
  redirectUris: string[];
  createdAt: Date | null;
}

/** What `oauth:client add` needs to know about the new client. */
interface NewClient {
  name: string;
  redirectUris: string[];
  confidential: boolean;
  scopes: readonly string[];
  resources: readonly string[];
}

/** SHA-256 of a secret, base64url without padding: how the plugin stores a client secret (`storeClientSecret: "hashed"`). */
async function hashClientSecret(secret: string): Promise<string> {
  const digest = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(secret),
  );
  return Buffer.from(digest).toString("base64url");
}

/**
 * The commands of `pnpm oauth:client` on its own connection (`CTXFLOW_DATABASE_URL`): they run
 * outside the server runtime, with no network. A client is written the way the plugin writes one
 * (PKCE required, authorization code and refresh grants, linked to the protected resources), with
 * `metadata.registration = "cli"` so the consent page shows it as registered by the administrator.
 */
export interface ClientAdmin {
  add(input: NewClient): Promise<{ clientId: string; clientSecret?: string }>;
  list(): Promise<ClientRow[]>;
  /** False when there is no such client. */
  setDisabled(clientId: string, disabled: boolean): Promise<boolean>;
  /** False when there is no such client. */
  remove(clientId: string): Promise<boolean>;
  close(): Promise<void>;
}

/** Opens the client administration on its own connection to `url`; the caller closes it. */
export function openClientAdmin(url: string): ClientAdmin {
  const client = postgres(url, { max: 1, onnotice: () => undefined });
  const db: PostgresJsDatabase<typeof schema> = drizzle(client, { schema });
  return {
    async add(input) {
      const clientId = randomUUID();
      const clientSecret = input.confidential
        ? randomBytes(32).toString("base64url")
        : undefined;
      const now = new Date();
      await db.transaction(async (tx) => {
        await tx.insert(oauthClient).values({
          id: randomUUID(),
          clientId,
          clientSecret:
            clientSecret === undefined
              ? null
              : await hashClientSecret(clientSecret),
          name: input.name,
          redirectUris: input.redirectUris,
          grantTypes: ["authorization_code", "refresh_token"],
          responseTypes: ["code"],
          tokenEndpointAuthMethod: input.confidential
            ? "client_secret_basic"
            : "none",
          applicationType: input.redirectUris.every((u) =>
            u.startsWith("https:"),
          )
            ? "web"
            : "native",
          scopes: [...input.scopes],
          requirePKCE: true,
          metadata: { registration: "cli" },
          createdAt: now,
          updatedAt: now,
        });
        // The protected resources exist once a server started; a fresh database gets them here.
        for (const identifier of input.resources) {
          await tx
            .insert(oauthResource)
            .values({
              id: randomUUID(),
              identifier,
              name: identifier,
              createdAt: now,
              updatedAt: now,
            })
            .onConflictDoNothing({ target: oauthResource.identifier });
          await tx.insert(oauthClientResource).values({
            id: randomUUID(),
            clientId,
            resourceId: identifier,
            createdAt: now,
          });
        }
      });
      return {
        clientId,
        ...(clientSecret === undefined ? {} : { clientSecret }),
      };
    },
    async list() {
      const rows = await db
        .select({
          clientId: oauthClient.clientId,
          clientDiscoveryId: oauthClient.clientDiscoveryId,
          metadata: oauthClient.metadata,
          name: oauthClient.name,
          disabled: oauthClient.disabled,
          secret: oauthClient.clientSecret,
          redirectUris: oauthClient.redirectUris,
          createdAt: oauthClient.createdAt,
        })
        .from(oauthClient)
        .orderBy(asc(oauthClient.createdAt));
      return rows.map((r) => ({
        clientId: r.clientId,
        clientDiscoveryId: r.clientDiscoveryId,
        metadata: r.metadata,
        name: r.name,
        disabled: r.disabled === true,
        confidential: r.secret !== null,
        redirectUris: r.redirectUris,
        createdAt: r.createdAt,
      }));
    },
    async setDisabled(clientId, disabled) {
      const rows = await db
        .update(oauthClient)
        .set({ disabled, updatedAt: new Date() })
        .where(eq(oauthClient.clientId, clientId))
        .returning({ id: oauthClient.id });
      return rows.length > 0;
    },
    async remove(clientId) {
      const rows = await db
        .delete(oauthClient)
        .where(eq(oauthClient.clientId, clientId))
        .returning({ id: oauthClient.id });
      return rows.length > 0;
    },
    close: () => client.end(),
  };
}
