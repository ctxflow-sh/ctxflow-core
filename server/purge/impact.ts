/**
 * What a delete takes with it: the counts behind the confirmation dialog. Cheap by design:
 * environments, projects and keys are counted from their own tables, and the spans come from the
 * chain heads (`seq` is the number of ledger events), not from counting ledger rows, so the figure
 * is approximate (it also counts the deduplicated resource and scope events).
 */
import { createError } from "h3";
import { and, eq, isNull, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { countByRole } from "#shared/access";
import type { DeleteImpact, PurgeIds, PurgeScope } from "#shared/purge";
import { invitation, member, project } from "../db/schema";
import { withTenant, type TenantTx, dbOf } from "../utils/tenant";
import { notFoundError } from "./index";

const countsRow = z.object({
  environments: z.coerce.number(),
  spans: z.coerce.number(),
  keys: z.coerce.number(),
  last: z.coerce.date().nullable(),
});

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

type Counts = z.infer<typeof countsRow>;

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
 * Counts of what deleting `scope` removes, in the caller's tenant (`tx` comes from `withTenant`
 * with the project set for the project and environment scopes). The ledger tables are isolated by
 * project, so an organization is counted one project at a time. 404 when the project or
 * environment is missing or already deleted. Members are not part of it: see `membersByRole`.
 */
export async function deleteImpact(
  tx: TenantTx,
  scope: PurgeScope,
  ids: PurgeIds[PurgeScope],
): Promise<DeleteImpact> {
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
  tx: TenantTx,
  organizationId: string,
): Promise<NonNullable<DeleteImpact["membersLosingAccess"]>> {
  const rows = await tx
    .select({ role: member.role })
    .from(member)
    .where(eq(member.organizationId, organizationId));
  return countByRole(rows.map((r) => r.role));
}

/** Pending invitations of an organization: the delete cancels them. */
export async function pendingInvitationCount(
  tx: TenantTx,
  organizationId: string,
): Promise<number> {
  const [row] = await tx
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
 * see it: the row policies hide it). Counts only, from `ctxflow_pending_impact` (`tx` has
 * `app.tenant_id` set). `userId` matters for an organization only, where the database checks that it
 * is an owner. 404 when nothing is pending there, 403 for a member who is not an owner. For an
 * organization, `membersLosingAccess` is read here, after that check.
 */
export async function pendingImpact(
  tx: TenantTx,
  scope: PurgeScope,
  ids: PurgeIds[PurgeScope],
  userId: string | null,
): Promise<DeleteImpact> {
  const projectId = "projectId" in ids ? ids.projectId : null;
  const environmentId = "environmentId" in ids ? ids.environmentId : null;
  const [raw] = await tx.execute(
    sql`select * from ctxflow_pending_impact(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${userId})`,
  );
  const row = pendingImpactRow.parse(raw);
  if (row.status === "forbidden") {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
  if (row.status === "not_pending") throw notFoundError(scope);
  return {
    projects: row.projects,
    environments: row.environments,
    spans: row.spans ?? 0,
    activeApiKeys: row.active_keys ?? 0,
    lastIngestAt: row.last_ingest?.toISOString() ?? null,
    ...(scope === "organization"
      ? { membersLosingAccess: await membersByRole(tx, ids.tenantId) }
      : {}),
  };
}

/** `pendingImpact` of a project or an environment of the caller's tenant, in its own read-only transaction. */
export function pendingImpactIn(
  scope: "project" | "environment",
  ids: PurgeIds["project"] | PurgeIds["environment"],
): Promise<DeleteImpact> {
  return withTenant(
    ids,
    (uow) => {
      const tx = dbOf(uow);
      return pendingImpact(tx, scope, ids, null);
    },
    {
      snapshot: true,
    },
  );
}
