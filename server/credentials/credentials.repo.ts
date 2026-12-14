import { and, desc, eq, sql } from "drizzle-orm";
import type { CredentialKind } from "#shared/credentials";
import { apikey, organization } from "../db/schema";
import { useDb } from "../utils/db";
import type { CredentialRow } from "./credentials.rules";

/** Columns of `apikey` that make a credential row; never the hash of the secret. */
const columns = {
  id: apikey.id,
  name: apikey.name,
  start: apikey.start,
  referenceId: apikey.referenceId,
  enabled: apikey.enabled,
  expiresAt: apikey.expiresAt,
  lastRequest: apikey.lastRequest,
  createdAt: apikey.createdAt,
  updatedAt: apikey.updatedAt,
  metadata: apikey.metadata,
};

const ownedBy = (kind: CredentialKind, referenceId: string) =>
  and(eq(apikey.configId, kind), eq(apikey.referenceId, referenceId));

/** The credentials of `kind` owned by `referenceId` (an organization or a user), newest first. */
export function listOwned(
  kind: CredentialKind,
  referenceId: string,
): Promise<CredentialRow[]> {
  return useDb()
    .select(columns)
    .from(apikey)
    .where(ownedBy(kind, referenceId))
    .orderBy(desc(apikey.createdAt), desc(apikey.id));
}

/** One credential of `kind` owned by `referenceId`, or undefined. */
export async function findOwned(
  kind: CredentialKind,
  referenceId: string,
  id: string,
): Promise<CredentialRow | undefined> {
  const [row] = await useDb()
    .select(columns)
    .from(apikey)
    .where(and(ownedBy(kind, referenceId), eq(apikey.id, id)));
  return row;
}

/**
 * Disables a credential (it stops resolving at once) and returns it; undefined when `referenceId`
 * does not own one with that id. Revoking twice keeps the first revocation time.
 */
export async function disableOwned(
  kind: CredentialKind,
  referenceId: string,
  id: string,
): Promise<CredentialRow | undefined> {
  const [row] = await useDb()
    .update(apikey)
    .set({
      enabled: false,
      updatedAt: sql`case when ${apikey.enabled} then now() else ${apikey.updatedAt} end`,
    })
    .where(and(ownedBy(kind, referenceId), eq(apikey.id, id)))
    .returning(columns);
  return row;
}

/**
 * Whether the organization exists and whether it carries the deleted marker (the same rule as
 * `findMembership`); undefined when there is no such organization.
 */
export async function findOrganizationState(
  organizationId: string,
): Promise<{ deleted: boolean } | undefined> {
  const [row] = await useDb()
    .select({
      deleted: sql<boolean>`ctxflow_organization_deleted(${organization.id})`,
    })
    .from(organization)
    .where(eq(organization.id, organizationId));
  return row;
}
