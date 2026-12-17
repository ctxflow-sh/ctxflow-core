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

/** Deletes a credential owned by `referenceId`, only to compensate a failed creation (no endpoint); false when there is none. */
export async function deleteOwned(
  kind: CredentialKind,
  referenceId: string,
  id: string,
): Promise<boolean> {
  const deleted = await useDb()
    .delete(apikey)
    .where(and(ownedBy(kind, referenceId), eq(apikey.id, id)))
    .returning({ id: apikey.id });
  return deleted.length > 0;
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

/**
 * Counts one request of the key against its rate limit, in one atomic UPDATE; false when the
 * estimate would pass `max`. Approximate sliding window over fixed windows of `windowSeconds`
 * aligned to the epoch (database clock, so every worker agrees):
 *
 *   estimated = prev_count * (1 - elapsed_in_window / windowSeconds) + current_count
 *
 * `request_count` is the count of the window that starts at `rate_window_start`, `rate_prev_count`
 * that of the window before. The row rolls on the first request of a new window: the same window
 * keeps its counts; the one right after moves `request_count` to `rate_prev_count`; an older (or no)
 * window starts from zero. The guard is in the WHERE, so a burst of concurrent requests cannot go
 * past `max`: the row lock makes the later statements see the earlier increments. A row whose
 * window is later than the statement's (the statement waited for the lock across a window change)
 * is accepted untouched.
 */
export async function consumeRate(
  id: string,
  windowSeconds: number,
  max: number,
): Promise<boolean> {
  const epoch = sql`extract(epoch from now())`;
  const window = sql`${windowSeconds}::double precision`;
  const current = sql`to_timestamp(floor(${epoch} / ${window}) * ${window})`;
  const previous = sql`to_timestamp((floor(${epoch} / ${window}) - 1) * ${window})`;
  const elapsed = sql`(${epoch} - floor(${epoch} / ${window}) * ${window}) / ${window}`;
  const prevCount = sql`case when ${apikey.rateWindowStart} = ${current} then ${apikey.ratePrevCount} when ${apikey.rateWindowStart} = ${previous} then ${apikey.requestCount} else 0 end`;
  const currentCount = sql`case when ${apikey.rateWindowStart} = ${current} then ${apikey.requestCount} else 0 end`;
  // A statement that took `now()` in a window the row has already left (another request, later in
  // time, got the lock first) is accepted without counting and leaves the row as it is: the window
  // never moves back, and the one count it does not add is not worth a second statement.
  const stale = sql`${apikey.rateWindowStart} > ${current}`;
  const rows = await useDb()
    .update(apikey)
    .set({
      ratePrevCount: sql`case when ${stale} then ${apikey.ratePrevCount} else ${prevCount} end`,
      requestCount: sql`case when ${stale} then ${apikey.requestCount} else ${currentCount} + 1 end`,
      rateWindowStart: sql`case when ${stale} then ${apikey.rateWindowStart} else ${current} end`,
    })
    .where(
      and(
        eq(apikey.id, id),
        sql`(${stale} or ${prevCount} * (1 - ${elapsed}) + ${currentCount} + 1 <= ${max})`,
      ),
    )
    .returning({ id: apikey.id });
  return rows.length > 0;
}

/** Runs a trivial query; it throws when the database cannot be reached. */
export async function probeDatabase(): Promise<void> {
  await useDb().execute(sql`select 1`);
}
