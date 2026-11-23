import { and, eq } from "drizzle-orm";
import { adapterSummarySchema, type AdapterSummary } from "#shared/adapters";
import { toAdapterVersion } from "../../../../../../control/adapters";
import {
  latestPublished,
  requireEnvironment,
} from "../../../../../../control/store";
import { adapter, adapterVersion } from "../../../../../../db/schema";

/** Adapters of an environment, each with its open draft and its latest published version. */
export default defineEventHandler(async (event): Promise<AdapterSummary[]> => {
  const ctx = await requirePermission(event, { adapter: ["read"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const scope = { tenantId: ctx.tenantId, projectId, environmentId };
  const summaries = await withTenant(
    ctx,
    async (tx) => {
      await requireEnvironment(tx, scope);
      const adapters = await tx
        .select()
        .from(adapter)
        .where(
          and(
            eq(adapter.tenantId, scope.tenantId),
            eq(adapter.projectId, projectId),
            eq(adapter.environmentId, environmentId),
          ),
        )
        .orderBy(adapter.name);
      const drafts = await tx
        .select()
        .from(adapterVersion)
        .where(
          and(
            eq(adapterVersion.tenantId, scope.tenantId),
            eq(adapterVersion.projectId, projectId),
            eq(adapterVersion.environmentId, environmentId),
            eq(adapterVersion.status, "draft"),
          ),
        );
      const published = await latestPublished(tx, scope);
      return adapters.map((a) => {
        const draft = drafts.find((v) => v.adapterId === a.id);
        const latest = published.find((v) => v.adapterId === a.id);
        return {
          id: a.id,
          name: a.name,
          kind: a.kind,
          createdAt: a.createdAt.toISOString(),
          draft: draft ? toAdapterVersion(draft) : null,
          published: latest ? toAdapterVersion(latest) : null,
        };
      });
    },
    { projectId },
  );
  return adapterSummarySchema.array().parse(summaries);
});
