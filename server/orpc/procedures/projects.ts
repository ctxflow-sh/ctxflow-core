import { and, desc, eq, sql } from "drizzle-orm";
import { z } from "zod";
import {
  DEFAULT_ENVIRONMENTS,
  DEFAULT_TEXT_RETENTION_DAYS,
} from "#shared/tenancy";
import { toDeleteResult } from "#shared/purge";
import { slugOrThrow } from "../../utils/slug";
import { versionKey } from "#shared/version-key";
import type { Project } from "#shared/contract/projects";
import { environment, organization, project } from "../../db/schema";
import {
  sourceTitles,
  sourceVersions,
  versionFactsOf,
} from "../../analytics/display-facts.repo";
import {
  capToLimit,
  checkCeiling,
  checkLimit,
  orgEntitlements,
} from "../../entitlements/resolve";
import { serializeByLimit } from "../../limits/serialize";
import {
  listPendingDeletions,
  markDeleted,
  purgeNow,
  restoreDeleted,
} from "../../purge";
import { deleteImpact, pendingImpactIn } from "../../purge/impact";
import {
  catalogPage,
  catalogRequest,
  chunkRowSchema,
  countsSelect,
  documentRowSchema,
  pageSql,
  toCounts,
} from "../../utils/catalog";
import { isUniqueViolation } from "../../utils/db-errors";
import { defaultLedgerRetentionDays } from "../../utils/ledger-retention";
import { withTenant, dbOf } from "../../utils/tenant";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission } from "../middleware";

const markerRow = z.object({ deleted: z.boolean() });
const projectCount = z.object({ count: z.number().int() });

/** The wire form of a project row: every field the table holds, times as ISO 8601. */
function toProject(row: typeof project.$inferSelect): Project {
  return {
    id: row.id,
    tenantId: row.tenantId,
    name: row.name,
    slug: row.slug,
    createdAt: row.createdAt.toISOString(),
    storeText: row.storeText,
    textRetentionDays: row.textRetentionDays,
    deletedAt: row.deletedAt?.toISOString() ?? null,
  };
}

export const projectsRouter = {
  list: os.projects.list
    .use(permission({ project: ["read"] }))
    .handler(async ({ context }) => {
      const { tenant } = context;
      const rows = await withTenant(tenant, (uow) => {
        const tx = dbOf(uow);
        return tx
          .select()
          .from(project)
          .where(eq(project.tenantId, tenant.tenantId))
          .orderBy(desc(project.createdAt));
      });
      return rows.map(toProject);
    }),
  create: os.projects.create
    .use(permission({ project: ["create"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenant } = context;
      const { name } = input;
      const slug = slugOrThrow(name);
      const entitlements = await orgEntitlements(tenant.tenantId);
      try {
        const created = await withTenant(tenant, async (uow) => {
          const tx = dbOf(uow);
          // Share-lock the organization row: deleting the organization takes it `FOR UPDATE` before it
          // marks the projects, so a project created now is either marked with the rest or refused.
          await tx
            .select({ id: organization.id })
            .from(organization)
            .where(eq(organization.id, tenant.tenantId))
            .for("share");
          const [row] = await tx.execute(
            sql`select ctxflow_organization_deleted(${tenant.tenantId}) as deleted`,
          );
          if (markerRow.parse(row).deleted) {
            throw errors.FORBIDDEN({
              message: "This organization was deleted",
            });
          }
          // Existing projects stay when the limit is lowered; only a new one is refused. Concurrent
          // creations are serialized so that they cannot all read the same count. Projects in their
          // grace period after a delete count too (the row policy hides them from the select), so a
          // restore never takes the organization over the limit.
          await serializeByLimit(
            tx,
            entitlements,
            "projects.max",
            tenant.tenantId,
          );
          // One statement, so the live and the pending counts read the same snapshot: a restore or a
          // delete that commits in between cannot be missed or counted twice.
          const [used] = await tx.execute(
            sql`select (select count(*) from ${project} where tenant_id = ${tenant.tenantId} and deleted_at is null)::int
          + (select count(*) from ctxflow_pending_deletions('project', ${tenant.tenantId}, null))::int as count`,
          );
          const current = projectCount.parse(used).count;
          await viaH3(errors, async () =>
            checkLimit(entitlements, "projects.max", current),
          );
          const [inserted] = await tx
            .insert(project)
            .values({
              id: crypto.randomUUID(),
              tenantId: tenant.tenantId,
              name,
              slug,
              textRetentionDays: capToLimit(
                entitlements,
                "retention.max_days",
                DEFAULT_TEXT_RETENTION_DAYS,
              ),
            })
            .returning();
          if (!inserted) throw new Error("project insert returned no row");
          // One statement gives every row the same `now()`: a distinct creation time per environment
          // keeps the listing (ordered by creation) in the order of `DEFAULT_ENVIRONMENTS`.
          const base = Date.now();
          const ledgerRetentionDays = capToLimit(
            entitlements,
            "retention.max_days",
            defaultLedgerRetentionDays(),
          );
          await tx.insert(environment).values(
            DEFAULT_ENVIRONMENTS.map((env, index) => ({
              id: crypto.randomUUID(),
              tenantId: tenant.tenantId,
              projectId: inserted.id,
              createdAt: new Date(base + index),
              ledgerRetentionDays,
              ...env,
            })),
          );
          return inserted;
        });
        return toProject(created);
      } catch (error) {
        if (isUniqueViolation(error)) {
          throw errors.CONFLICT({
            message: "A project with this name already exists",
          });
        }
        throw error;
      }
    }),
  get: os.projects.get
    .use(permission({ project: ["read"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenant } = context;
      const { projectId } = input;
      const [found] = await withTenant(
        tenant,
        (uow) => {
          const tx = dbOf(uow);
          return tx
            .select()
            .from(project)
            .where(
              and(
                eq(project.tenantId, tenant.tenantId),
                eq(project.id, projectId),
              ),
            );
        },
        { projectId },
      );
      if (!found) throw errors.NOT_FOUND({ message: "Project not found" });
      return toProject(found);
    }),
  update: os.projects.update
    .use(permission({ project: ["update"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenant } = context;
      const { projectId, name } = input;
      const [updated] = await withTenant(
        tenant,
        (uow) => {
          const tx = dbOf(uow);
          return tx
            .update(project)
            .set({ name })
            .where(
              and(
                eq(project.tenantId, tenant.tenantId),
                eq(project.id, projectId),
              ),
            )
            .returning();
        },
        { projectId },
      );
      if (!updated) throw errors.NOT_FOUND({ message: "Project not found" });
      return toProject(updated);
    }),
  delete: os.projects.delete
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenantId, userId } = context.tenant;
      const { purgeAfter } = await viaH3(errors, () =>
        markDeleted(
          "project",
          { tenantId, projectId: input.projectId },
          userId,
        ),
      );
      return toDeleteResult(purgeAfter);
    }),
  updateSettings: os.projects.updateSettings
    .use(permission({ project: ["update"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenant } = context;
      const { projectId, ...patch } = input;
      const entitlements = await orgEntitlements(tenant.tenantId);
      const scope = and(
        eq(project.tenantId, tenant.tenantId),
        eq(project.id, projectId),
      );
      return withTenant(
        tenant,
        async (uow) => {
          const tx = dbOf(uow);
          // 404 for a missing project comes before the limit check.
          const [found] = await tx
            .select({ id: project.id })
            .from(project)
            .where(scope);
          if (!found) throw errors.NOT_FOUND({ message: "Project not found" });
          if (patch.textRetentionDays !== undefined) {
            const days = patch.textRetentionDays;
            await viaH3(errors, async () =>
              checkCeiling(entitlements, "retention.max_days", days),
            );
          }
          const [updated] = await tx
            .update(project)
            .set(patch)
            .where(scope)
            .returning({
              storeText: project.storeText,
              textRetentionDays: project.textRetentionDays,
            });
          if (!updated) {
            throw errors.NOT_FOUND({ message: "Project not found" });
          }
          return updated;
        },
        { projectId },
      );
    }),
  pendingImpact: os.projects.pendingImpact
    .use(permission({ project: ["delete"] }))
    .handler(({ context, input, errors }) =>
      viaH3(errors, () =>
        pendingImpactIn("project", {
          tenantId: context.tenant.tenantId,
          projectId: input.projectId,
        }),
      ),
    ),
  deleteImpact: os.projects.deleteImpact
    .use(permission({ project: ["delete"] }))
    .handler(({ context, input, errors }) => {
      const { tenant } = context;
      const { projectId } = input;
      return viaH3(errors, () =>
        withTenant(
          tenant,
          (uow) => {
            const tx = dbOf(uow);
            return deleteImpact(tx, "project", {
              tenantId: tenant.tenantId,
              projectId,
            });
          },
          { projectId, snapshot: true },
        ),
      );
    }),
  deletedEnvironments: os.projects.deletedEnvironments
    .use(permission({ environment: ["delete"] }))
    .handler(({ context, input }) =>
      listPendingDeletions(
        "environment",
        context.tenant.tenantId,
        input.projectId,
      ),
    ),
  purge: os.projects.purge
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenantId, userId } = context.tenant;
      await viaH3(errors, () =>
        purgeNow("project", { tenantId, projectId: input.projectId }, userId),
      );
      return { purging: true } as const;
    }),
  restore: os.projects.restore
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenantId, userId } = context.tenant;
      await viaH3(errors, () =>
        restoreDeleted(
          "project",
          { tenantId, projectId: input.projectId },
          userId,
        ),
      );
      return { restored: true } as const;
    }),
  catalog: {
    documents: os.projects.catalog.documents
      .use(permission({ project: ["read"] }))
      .handler(async ({ context, input, errors }) => {
        // The path parameter rides along in `query`; the catalog reads only its own fields.
        const { projectId } = input;
        const query = input;
        const tenant = context.tenant;
        const { after, items } = await viaH3(errors, () =>
          catalogRequest(tenant, projectId, query),
        );
        const groups = sql`
    select coalesce(source_id, '') as source_key,
      md5(coalesce(source_id, '')) as key_hash,
      count(distinct item_ref)::int as chunks, ${countsSelect},
      (sum(count(*) filter (where first_in_turn)) over ())::int as cov_retrieved,
      (sum(count(*) filter (where first_in_turn and source_id is null)) over ())::int as cov_without_source
    from ci
    group by coalesce(source_id, '')`;
        const [rows, versions, titles] = await withTenant(
          tenant,
          async (uow) => {
            const tx = dbOf(uow);
            const pageRows = await tx.execute(
              pageSql(
                items,
                groups,
                after,
                query.limit,
                sql`md5(coalesce(source_id, ''))`,
                sql`source_key = ''`,
              ),
            );
            const parsed = pageRows.map((r) => documentRowSchema.parse(r));
            // Display facts: the version numbers and the declared titles of the documents of this page.
            const scope = {
              tenantId: tenant.tenantId,
              projectId,
              environmentId: query.environment ?? null,
            };
            const pageIds = parsed
              .slice(0, query.limit)
              .flatMap((r) => (r.source_key === "" ? [] : [r.source_key]));
            const versions = await sourceVersions(
              tx,
              scope,
              pageIds,
              "document",
            );
            const titles = await sourceTitles(tx, scope, pageIds);
            return [parsed, versions, titles] as const;
          },
          { projectId, snapshot: true },
        );
        const { page, nextCursor } = catalogPage(rows, query.limit, after);
        // The coverage counts the whole consulted set, the same on every row; an empty page has none.
        const cov = rows[0] ?? { cov_retrieved: 0, cov_without_source: 0 };
        return {
          items: page.map((r) => ({
            sourceId: r.source_key === "" ? null : r.source_key,
            chunks: r.chunks,
            sourceTitle:
              r.source_key === "" ? null : (titles.get(r.source_key) ?? null),
            versionsLookedUp: query.environment !== undefined,
            versionFacts: r.versions.map((v) =>
              r.source_key === ""
                ? null
                : versionFactsOf(
                    versions.get(r.source_key),
                    versionKey(v, null),
                  ),
            ),
            ...toCounts(r),
          })),
          nextCursor,
          coverage: {
            retrieved: cov.cov_retrieved,
            withoutSource: cov.cov_without_source,
          },
        };
      }),
    chunks: os.projects.catalog.chunks
      .use(permission({ project: ["read"] }))
      .handler(async ({ context, input, errors }) => {
        const { tenant } = context;
        const { projectId, ...query } = input;
        // The source is one of the partition keys of the first-in-turn window, so it narrows the read.
        const { after, items } = await viaH3(errors, () =>
          catalogRequest(
            tenant,
            projectId,
            query,
            (q) =>
              sql`coalesce(nullif(d.declared ->> 'ctxflow.source_id', ''), '') = ${q.source ?? ""}`,
          ),
        );
        const groups = sql`
      select item_ref, min(kind) as kind, md5(item_ref) as key_hash, ${countsSelect}
      from ci
      group by item_ref`;
        const rows = await withTenant(
          tenant,
          (uow) => {
            const tx = dbOf(uow);
            return tx.execute(
              pageSql(items, groups, after, query.limit, sql`md5(item_ref)`),
            );
          },
          { projectId, snapshot: true },
        );
        const { page, nextCursor } = catalogPage(
          rows.map((r) => chunkRowSchema.parse(r)),
          query.limit,
          after,
        );
        return {
          items: page.map((r) => ({
            itemRef: r.item_ref,
            kind: r.kind,
            ...toCounts(r),
          })),
          nextCursor,
        };
      }),
  },
};
