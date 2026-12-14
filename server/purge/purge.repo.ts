/**
 * All I/O of the deletion module: the database functions of the soft delete
 * (`ctxflow_mark_deleted`, `ctxflow_cancel_deletion`, `ctxflow_expedite_deletion`,
 * `ctxflow_pending_deletions`), the organization side effects (invitations, sessions), the counts
 * behind the confirmation dialog and the cross-tenant steps of `purge:sweep` (SECURITY DEFINER
 * functions owned by `ctxflow_purger`, migration 0075).
 */
import { and, asc, eq, inArray, isNull, ne, sql, type SQL } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import { z } from "zod";
import { countByRole, type OrgRole } from "#shared/access";
import {
  graceEnd,
  PURGE_SCOPES,
  purgeNowStatusSchema,
  restoreStatusSchema,
  type DeleteImpact,
  type PendingDeletion,
  type PendingOrganization,
  type PurgeIds,
  type PurgeNowStatus,
  type PurgeScope,
  type RestoreStatus,
} from "#shared/purge";
import * as schema from "../db/schema";
import { invitation, member, project } from "../db/schema";
import { useDb } from "../utils/db";
import { dbOf, type TenantTx, type Tx } from "../utils/tenant";
import {
  argsOf,
  assertPendingImpact,
  notFoundError,
  type AccountOrganizations,
  type MarkedDeleted,
} from "./purge.rules";

type Db = PostgresJsDatabase<typeof schema>;

const markedRow = z.object({ at: z.coerce.date().nullable() });
const restoredRow = z.object({ status: restoreStatusSchema });
const expeditedRow = z.object({ status: purgeNowStatusSchema });

/**
 * `ctxflow_mark_deleted` on a transaction where `app.tenant_id` is already set. Null when the live
 * target does not exist.
 */
export async function markDeleted<S extends PurgeScope>(
  uow: Tx,
  scope: S,
  ids: PurgeIds[S],
  requestedBy: string,
): Promise<MarkedDeleted | null> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await dbOf(uow).execute(
    sql`select ctxflow_mark_deleted(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${requestedBy}) as at`,
  );
  const { at } = markedRow.parse(row);
  if (at === null) return null;
  return { deletedAt: at, purgeAfter: graceEnd(at) };
}

/** `ctxflow_cancel_deletion`: `restored`, or why not. */
export async function restoreDeleted<S extends PurgeScope>(
  uow: Tx,
  scope: S,
  ids: PurgeIds[S],
  cancelledBy: string,
): Promise<RestoreStatus> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await dbOf(uow).execute(
    sql`select ctxflow_cancel_deletion(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${cancelledBy}) as status`,
  );
  return restoredRow.parse(row).status;
}

/** `ctxflow_expedite_deletion`: `expedited`, or why not. Idempotent. */
export async function expediteDeletion<S extends PurgeScope>(
  uow: Tx,
  scope: S,
  ids: PurgeIds[S],
  expeditedBy: string,
): Promise<PurgeNowStatus> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await dbOf(uow).execute(
    sql`select ctxflow_expedite_deletion(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${expeditedBy}) as status`,
  );
  return expeditedRow.parse(row).status;
}

const pendingRow = z.object({
  id: z.string(),
  name: z.string(),
  deleted_at: z.coerce.date(),
  purging: z.boolean(),
});

/** The environments of a project, or the projects of the tenant, in their grace period. */
export async function listPendingDeletions(
  uow: Tx,
  scope: "environment" | "project",
  tenantId: string,
  projectId: string | null,
): Promise<PendingDeletion[]> {
  const rows = await dbOf(uow).execute(
    sql`select id, name, deleted_at, purging from ctxflow_pending_deletions(${scope}, ${tenantId}, ${projectId})`,
  );
  return rows.map((raw) => {
    const row = pendingRow.parse(raw);
    return {
      id: row.id,
      name: row.name,
      deletedAt: row.deleted_at.toISOString(),
      purgeAfter: graceEnd(row.deleted_at).toISOString(),
      purging: row.purging,
    };
  });
}

/**
 * Sets `app.tenant_id` on a transaction that is not scoped to one tenant (`withTransaction`): the
 * account delete marks several organizations in one transaction, which `withTenant` cannot do.
 */
export async function setTenant(uow: Tx, tenantId: string): Promise<void> {
  await dbOf(uow).execute(
    sql`select set_config('app.tenant_id', ${tenantId}, true)`,
  );
}

/** Cancels the pending invitations of an organization. */
export async function cancelInvitations(
  uow: Tx,
  organizationId: string,
): Promise<void> {
  await dbOf(uow)
    .update(invitation)
    .set({ status: "canceled" })
    .where(
      and(
        eq(invitation.organizationId, organizationId),
        eq(invitation.status, "pending"),
      ),
    );
}

/** The sessions that have the organization active. */
export function sessionsActiveIn(
  uow: Tx,
  organizationId: string,
): Promise<{ id: string; userId: string }[]> {
  return dbOf(uow)
    .select({ id: schema.session.id, userId: schema.session.userId })
    .from(schema.session)
    .where(eq(schema.session.activeOrganizationId, organizationId));
}

/** Memberships of `userIds` in organizations not marked deleted, oldest first. */
export function liveMemberships(
  uow: Tx,
  userIds: readonly string[],
): Promise<{ userId: string; organizationId: string }[]> {
  return dbOf(uow)
    .select({ userId: member.userId, organizationId: member.organizationId })
    .from(member)
    .where(
      and(
        inArray(member.userId, [...userIds]),
        sql`not ctxflow_organization_deleted(${member.organizationId})`,
      ),
    )
    .orderBy(asc(member.createdAt));
}

/** Points a session at an organization (null: none). */
export async function setActiveOrganization(
  uow: Tx,
  sessionId: string,
  organizationId: string | null,
): Promise<void> {
  await dbOf(uow)
    .update(schema.session)
    .set({ activeOrganizationId: organizationId })
    .where(eq(schema.session.id, sessionId));
}

const pendingOrganizationRow = z.object({
  id: z.string(),
  name: z.string(),
  requested_at: z.coerce.date(),
  purging: z.boolean(),
});

/** The organizations of a user, as owner, in their grace period with the purge not started. */
export async function listPendingOrganizations(
  userId: string,
): Promise<PendingOrganization[]> {
  const rows = await useDb().execute(
    sql`select id, name, requested_at, purging from ctxflow_pending_organizations(${userId})`,
  );
  return rows.map((raw) => {
    const row = pendingOrganizationRow.parse(raw);
    return {
      id: row.id,
      name: row.name,
      requestedAt: row.requested_at.toISOString(),
      purgeAfter: graceEnd(row.requested_at).toISOString(),
      purging: row.purging,
    };
  });
}

/** Locks the organizations of a user, by id (the order `member_keep_owner` also uses). */
export async function lockOrganizationsOf(
  uow: Tx,
  userId: string,
): Promise<void> {
  await dbOf(uow).execute(sql`
    select o.id from organization o
    where o.id in (select m.organization_id from member m where m.user_id = ${userId})
    order by o.id for update`);
}

const accountRowSchema = z.object({
  id: z.string(),
  name: z.string(),
  members: z.coerce.number(),
  owners: z.coerce.number(),
  is_owner: z.boolean(),
});

/** Members of an organization other than `userId`, by role (the first role of a comma-separated value). */
async function otherMembersByRole(
  db: Db | TenantTx,
  organizationId: string,
  userId: string,
): Promise<Partial<Record<OrgRole, number>>> {
  const rows = await db
    .select({ role: member.role })
    .from(member)
    .where(
      and(eq(member.organizationId, organizationId), ne(member.userId, userId)),
    );
  return countByRole(rows.map((r) => r.role));
}

async function loadAccountOrganizations(
  db: Db | TenantTx,
  userId: string,
): Promise<AccountOrganizations> {
  const rows = await db.execute(sql`
    select o.id, o.name,
      (select count(*) from member x where x.organization_id = o.id) as members,
      (select count(*) from member x where x.organization_id = o.id
         and 'owner' = any (string_to_array(x.role, ','))) as owners,
      'owner' = any (string_to_array(m.role, ',')) as is_owner
    from member m
    join organization o on o.id = m.organization_id
    where m.user_id = ${userId} and not ctxflow_organization_deleted(o.id)
    order by o.name`);
  const result: AccountOrganizations = { alone: [], blocking: [] };
  for (const raw of rows) {
    const row = accountRowSchema.parse(raw);
    if (row.members === 1) result.alone.push({ id: row.id, name: row.name });
    else if (row.is_owner && row.owners === 1) {
      result.blocking.push({
        id: row.id,
        name: row.name,
        members: row.members,
        others: await otherMembersByRole(db, row.id, userId),
      });
    }
  }
  return result;
}

/** Organizations of `userId` (not already marked deleted) sorted into those that go and those that block. */
export function accountOrganizations(
  userId: string,
): Promise<AccountOrganizations> {
  return loadAccountOrganizations(useDb(), userId);
}

/** `accountOrganizations` inside a transaction (the account delete, after the lock). */
export function accountOrganizationsIn(
  uow: Tx,
  userId: string,
): Promise<AccountOrganizations> {
  return loadAccountOrganizations(dbOf(uow), userId);
}

const countsRow = z.object({
  environments: z.coerce.number(),
  spans: z.coerce.number(),
  keys: z.coerce.number(),
  last: z.coerce.date().nullable(),
});

type Counts = z.infer<typeof countsRow>;

/** The live environments the delete covers, as a condition on alias `e`. */
function coveredEnvironments(ids: PurgeIds[PurgeScope]): SQL {
  const parts: SQL[] = [
    sql`e.tenant_id = ${ids.tenantId}`,
    sql`e.deleted_at is null`,
  ];
  if ("projectId" in ids) parts.push(sql`e.project_id = ${ids.projectId}`);
  if ("environmentId" in ids) parts.push(sql`e.id = ${ids.environmentId}`);
  return sql.join(parts, sql` and `);
}

/** Counts of the live environments a delete covers; `ids` must carry the project when the RLS needs it. */
async function countCovered(tx: TenantTx, ids: PurgeIds[PurgeScope]) {
  const covered = coveredEnvironments(ids);
  const [row] = await tx.execute(sql`
    select
      (select count(*) from environment e where ${covered}) as environments,
      (select coalesce(sum(h.seq), 0) from evidence_chain_head h
         join environment e on e.tenant_id = h.tenant_id and e.project_id = h.project_id and e.id = h.environment_id
         where ${covered}) as spans,
      (select count(*) from api_key k
         join environment e on e.tenant_id = k.tenant_id and e.project_id = k.project_id and e.id = k.environment_id
         where ${covered} and k.revoked_at is null) as keys,
      (select max((select ev.received_at from evidence_event ev
           where ev.tenant_id = h.tenant_id and ev.project_id = h.project_id
             and ev.environment_id = h.environment_id and ev.seq = h.seq))
         from evidence_chain_head h
         join environment e on e.tenant_id = h.tenant_id and e.project_id = h.project_id and e.id = h.environment_id
         where ${covered}) as last`);
  return countsRow.parse(row);
}

/** Sums the counts of every live project of the tenant, one project at a time (the ledger RLS needs `app.project_id`). */
async function countOrganization(
  tx: TenantTx,
  tenantId: string,
): Promise<{ counts: Counts; projects: number }> {
  const live = await tx
    .select({ id: project.id })
    .from(project)
    .where(and(eq(project.tenantId, tenantId), isNull(project.deletedAt)));
  let counts: Counts = { environments: 0, spans: 0, keys: 0, last: null };
  for (const { id } of live) {
    await tx.execute(sql`select set_config('app.project_id', ${id}, true)`);
    const part = await countCovered(tx, { tenantId, projectId: id });
    const last = [counts.last, part.last].filter((d) => d !== null).sort();
    counts = {
      environments: counts.environments + part.environments,
      spans: counts.spans + part.spans,
      keys: counts.keys + part.keys,
      last: last.at(-1) ?? null,
    };
  }
  return { counts, projects: live.length };
}

/**
 * Counts of what deleting `scope` removes, in the caller's tenant (`uow` comes from `withTenant`
 * with the project set for the project and environment scopes). The ledger tables are isolated by
 * project, so an organization is counted one project at a time. 404 when the project or
 * environment is missing or already deleted. Members are not part of it: see `membersByRole`.
 */
export async function deleteImpact(
  uow: Tx,
  scope: PurgeScope,
  ids: PurgeIds[PurgeScope],
): Promise<DeleteImpact> {
  const tx = dbOf(uow);
  let counts: Counts;
  let projects: number | null = null;
  if (scope === "organization") {
    ({ counts, projects } = await countOrganization(tx, ids.tenantId));
  } else {
    counts = await countCovered(tx, ids);
    // A project with no live environment still exists; an environment that is not live does not.
    const missing =
      scope === "environment"
        ? counts.environments === 0
        : "projectId" in ids &&
          (
            await tx
              .select({ id: project.id })
              .from(project)
              .where(eq(project.id, ids.projectId))
          ).length === 0;
    if (missing) throw notFoundError(scope);
  }
  return {
    projects,
    environments: scope === "environment" ? null : counts.environments,
    spans: counts.spans,
    activeApiKeys: counts.keys,
    lastIngestAt: counts.last?.toISOString() ?? null,
  };
}

/** Members of an organization by role (the highest role of a comma-separated value counts). */
export async function membersByRole(
  uow: Tx,
  organizationId: string,
): Promise<NonNullable<DeleteImpact["membersLosingAccess"]>> {
  const rows = await dbOf(uow)
    .select({ role: member.role })
    .from(member)
    .where(eq(member.organizationId, organizationId));
  return countByRole(rows.map((r) => r.role));
}

/** Pending invitations of an organization: the delete cancels them. */
export async function pendingInvitationCount(
  uow: Tx,
  organizationId: string,
): Promise<number> {
  const [row] = await dbOf(uow)
    .select({ n: sql<number>`count(*)::int` })
    .from(invitation)
    .where(
      and(
        eq(invitation.organizationId, organizationId),
        eq(invitation.status, "pending"),
      ),
    );
  return row?.n ?? 0;
}

const pendingImpactRow = z.object({
  status: z.enum(["ok", "forbidden", "not_pending"]),
  projects: z.coerce.number().nullable(),
  environments: z.coerce.number().nullable(),
  spans: z.coerce.number().nullable(),
  active_keys: z.coerce.number().nullable(),
  last_ingest: z.coerce.date().nullable(),
});

/**
 * What a "Delete now" takes with it, for something that is pending deletion (`deleteImpact` cannot
 * see it: the row policies hide it). Counts only, from `ctxflow_pending_impact` (`uow` has
 * `app.tenant_id` set). `userId` matters for an organization only, where the database checks that it
 * is an owner. 404 when nothing is pending there, 403 for a member who is not an owner. For an
 * organization, `membersLosingAccess` is read here, after that check.
 */
export async function pendingImpact(
  uow: Tx,
  scope: PurgeScope,
  ids: PurgeIds[PurgeScope],
  userId: string | null,
): Promise<DeleteImpact> {
  const projectId = "projectId" in ids ? ids.projectId : null;
  const environmentId = "environmentId" in ids ? ids.environmentId : null;
  const [raw] = await dbOf(uow).execute(
    sql`select * from ctxflow_pending_impact(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${userId})`,
  );
  const row = pendingImpactRow.parse(raw);
  assertPendingImpact(scope, row.status);
  return {
    projects: row.projects,
    environments: row.environments,
    spans: row.spans ?? 0,
    activeApiKeys: row.active_keys ?? 0,
    lastIngestAt: row.last_ingest?.toISOString() ?? null,
    ...(scope === "organization"
      ? { membersLosingAccess: await membersByRole(uow, ids.tenantId) }
      : {}),
  };
}

const dueRow = z.object({
  scope: z.enum(PURGE_SCOPES),
  tenant_id: z.string(),
  project_id: z.string().nullable(),
  environment_id: z.string().nullable(),
});

const stepRow = z.object({
  rows_deleted: z.coerce.number(),
  finished: z.boolean(),
});

/** A purge target as the database lists it. */
export interface Due {
  scope: PurgeScope;
  tenantId: string;
  projectId: string | null;
  environmentId: string | null;
}

/** Everything past its grace period, environments first (cross-tenant, through `ctxflow_purge_due`). */
export async function listDue(limit: number): Promise<Due[]> {
  const rows = await useDb().execute(
    sql`select scope, tenant_id, project_id, environment_id from ctxflow_purge_due(${limit})`,
  );
  return rows.map((row) => {
    const r = dueRow.parse(row);
    return {
      scope: r.scope,
      tenantId: r.tenant_id,
      projectId: r.project_id,
      environmentId: r.environment_id,
    };
  });
}

/** One bounded step on one target (one transaction in the database). */
export async function purgeStep(
  d: Due,
  batch: number,
): Promise<{ rows: number; finished: boolean }> {
  const [row] = await useDb().execute(
    sql`select rows_deleted, finished from ctxflow_purge_step(${d.scope}, ${d.tenantId}, ${d.projectId}, ${d.environmentId}, ${batch})`,
  );
  const r = stepRow.parse(row);
  return { rows: r.rows_deleted, finished: r.finished };
}
