import { and, desc, eq, isNull, sql } from "drizzle-orm";
import { z } from "zod";
import type { DeleteImpact, PurgeIds } from "#shared/purge";
import { environment, organization, project } from "../db/schema";
import { conflict } from "../errors";
import type { Entitlements } from "../entitlements/resolve";
import { serializeByLimit } from "../limits/limits.repo";
import { deleteImpact } from "../purge/purge.repo";
import { uniqueViolationConstraint } from "../utils/db-errors";
import { dbOf, type Tx } from "../utils/tenant";

export type ProjectRow = typeof project.$inferSelect;
export type NewProjectRow = typeof project.$inferInsert;
export type NewEnvironmentRow = typeof environment.$inferInsert;

const markerRow = z.object({ deleted: z.boolean() });
const projectCount = z.object({ count: z.number().int() });

/** The projects of a tenant, newest first; only `onlyProjectId` when the caller is limited to one project. */
export function list(
  uow: Tx,
  tenantId: string,
  onlyProjectId?: string,
): Promise<ProjectRow[]> {
  return dbOf(uow)
    .select()
    .from(project)
    .where(
      and(
        eq(project.tenantId, tenantId),
        onlyProjectId === undefined ? undefined : eq(project.id, onlyProjectId),
      ),
    )
    .orderBy(desc(project.createdAt));
}

/** One project of the tenant, or undefined. */
export async function find(
  uow: Tx,
  tenantId: string,
  projectId: string,
): Promise<ProjectRow | undefined> {
  const [found] = await dbOf(uow)
    .select()
    .from(project)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)));
  return found;
}

/** The live demo project of the tenant (at most one), or undefined. */
export async function findLiveDemo(
  uow: Tx,
  tenantId: string,
): Promise<ProjectRow | undefined> {
  const [found] = await dbOf(uow)
    .select()
    .from(project)
    .where(
      and(
        eq(project.tenantId, tenantId),
        eq(project.kind, "demo"),
        isNull(project.deletedAt),
      ),
    );
  return found;
}

/** True when the project exists in the tenant. */
export async function exists(
  uow: Tx,
  tenantId: string,
  projectId: string,
): Promise<boolean> {
  const [found] = await dbOf(uow)
    .select({ id: project.id })
    .from(project)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)));
  return found !== undefined;
}

/**
 * Share-locks the organization row: deleting the organization takes it `FOR UPDATE` before it
 * marks the projects, so a project created now is either marked with the rest or refused.
 */
export async function lockOrganizationShared(
  uow: Tx,
  tenantId: string,
): Promise<void> {
  await dbOf(uow)
    .select({ id: organization.id })
    .from(organization)
    .where(eq(organization.id, tenantId))
    .for("share");
}

/** True when the organization carries the deleted marker. */
export async function isOrganizationDeleted(
  uow: Tx,
  tenantId: string,
): Promise<boolean> {
  const [row] = await dbOf(uow).execute(
    sql`select ctxflow_organization_deleted(${tenantId}) as deleted`,
  );
  return markerRow.parse(row).deleted;
}

/** Serializes the concurrent creators of a limit (advisory lock held until the transaction ends). */
export function lockByLimit(
  uow: Tx,
  entitlements: Entitlements,
  tenantId: string,
): Promise<void> {
  return serializeByLimit(dbOf(uow), entitlements, "projects.max", tenantId);
}

/**
 * Live projects plus those in their grace period (the row policy hides them from a select), in one
 * statement so both counts read the same snapshot: a restore or a delete that commits in between
 * cannot be missed or counted twice.
 */
export async function countLiveAndPending(
  uow: Tx,
  tenantId: string,
): Promise<number> {
  const [used] = await dbOf(uow).execute(
    sql`select (select count(*) from ${project} where tenant_id = ${tenantId} and deleted_at is null)::int
          + (select count(*) from ctxflow_pending_deletions('project', ${tenantId}, null))::int as count`,
  );
  return projectCount.parse(used).count;
}

/** Messages of the two conflicts of `insert`, by the constraint that failed. */
export const NAME_TAKEN_MESSAGE = "A project with this name already exists";
const DEMO_EXISTS_MESSAGE = "The demo project already exists";

/** Inserts a project; a name (slug) that exists in the tenant, or a second demo, is a conflict. */
export async function insert(
  uow: Tx,
  values: NewProjectRow,
): Promise<ProjectRow> {
  try {
    const [inserted] = await dbOf(uow)
      .insert(project)
      .values(values)
      .returning();
    if (!inserted) throw new Error("project insert returned no row");
    return inserted;
  } catch (error) {
    const constraint = uniqueViolationConstraint(error);
    if (constraint === "project_tenant_demo_uq")
      throw conflict(DEMO_EXISTS_MESSAGE);
    if (constraint === "project_tenant_slug_uq")
      throw conflict(NAME_TAKEN_MESSAGE);
    throw error;
  }
}

/** Inserts the environments of a new project in one statement. */
export async function insertEnvironments(
  uow: Tx,
  values: NewEnvironmentRow[],
): Promise<void> {
  await dbOf(uow).insert(environment).values(values);
}

/** Renames a project; undefined when it does not exist. */
export async function rename(
  uow: Tx,
  tenantId: string,
  projectId: string,
  name: string,
): Promise<ProjectRow | undefined> {
  const [updated] = await dbOf(uow)
    .update(project)
    .set({ name })
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)))
    .returning();
  return updated;
}

/** The text settings of a project. */
export interface ProjectSettings {
  storeText: boolean;
  textRetentionDays: number;
}

/** Applies a patch of the text settings; undefined when the project does not exist. */
export async function updateSettings(
  uow: Tx,
  tenantId: string,
  projectId: string,
  patch: { storeText?: boolean; textRetentionDays?: number },
): Promise<ProjectSettings | undefined> {
  const [updated] = await dbOf(uow)
    .update(project)
    .set(patch)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)))
    .returning({
      storeText: project.storeText,
      textRetentionDays: project.textRetentionDays,
    });
  return updated;
}

/** What deleting the project takes with it (read-model counts; see `purge.repo.ts` and `purge.rules.ts` in `server/purge`). */
export function projectDeleteImpact(
  uow: Tx,
  ids: PurgeIds["project"],
): Promise<DeleteImpact> {
  return deleteImpact(uow, "project", ids);
}
