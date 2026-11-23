import { documentDigest } from "./adapters";
import { and, desc, eq } from "drizzle-orm";
import type { Permissions, TenantContext } from "../utils/require-permission";
import type { TenantTx } from "../utils/tenant";
import { adapter, adapterVersion, environment } from "../db/schema";
import { adapterDraftBodySchema, type AdapterDocument } from "#shared/adapters";

/** Where an adapter lives: the scope of every control-plane query. */
export interface EnvironmentScope {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** Throws 404 unless the environment exists in the project of the tenant. */
export async function requireEnvironment(
  tx: TenantTx,
  scope: EnvironmentScope,
): Promise<void> {
  const [env] = await tx
    .select({ id: environment.id })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, scope.tenantId),
        eq(environment.projectId, scope.projectId),
        eq(environment.id, scope.environmentId),
      ),
    );
  if (!env) {
    throw createError({
      statusCode: 404,
      statusMessage: "Environment not found",
    });
  }
}

/** The adapter row, or 404. */
export async function requireAdapter(
  tx: TenantTx,
  scope: EnvironmentScope,
  adapterId: string,
) {
  const [row] = await tx
    .select()
    .from(adapter)
    .where(
      and(
        eq(adapter.tenantId, scope.tenantId),
        eq(adapter.projectId, scope.projectId),
        eq(adapter.environmentId, scope.environmentId),
        eq(adapter.id, adapterId),
      ),
    );
  if (!row) {
    throw createError({ statusCode: 404, statusMessage: "Adapter not found" });
  }
  return row;
}

/** Latest published version of every adapter of the environment (one row per adapter). */
export function latestPublished(tx: TenantTx, scope: EnvironmentScope) {
  return tx
    .selectDistinctOn([adapterVersion.adapterId])
    .from(adapterVersion)
    .where(
      and(
        eq(adapterVersion.tenantId, scope.tenantId),
        eq(adapterVersion.projectId, scope.projectId),
        eq(adapterVersion.environmentId, scope.environmentId),
        eq(adapterVersion.status, "published"),
      ),
    )
    .orderBy(adapterVersion.adapterId, desc(adapterVersion.publishedAt));
}

/** Authorizes a management request and reads the route params that locate an adapter. */
export async function adapterRequest(
  event: Parameters<typeof requirePermission>[0],
  permissions: Permissions,
): Promise<{
  ctx: TenantContext;
  scope: EnvironmentScope;
  adapterId: string;
}> {
  const ctx = await requirePermission(event, permissions);
  const projectId = getRouterParam(event, "projectId") ?? "";
  return {
    ctx,
    scope: {
      tenantId: ctx.tenantId,
      projectId,
      environmentId: getRouterParam(event, "environmentId") ?? "",
    },
    adapterId: getRouterParam(event, "adapterId") ?? "",
  };
}

/** The open draft of an adapter, locked for the transaction, or undefined. */
export async function lockDraft(tx: TenantTx, adapterId: string) {
  const [draft] = await tx
    .select()
    .from(adapterVersion)
    .where(
      and(
        eq(adapterVersion.adapterId, adapterId),
        eq(adapterVersion.status, "draft"),
      ),
    )
    .for("update");
  return draft;
}

/** Replaces the document of the open draft, or inserts a new draft when there is none. */
export async function saveDraft(
  tx: TenantTx,
  scope: EnvironmentScope,
  adapterId: string,
  document: AdapterDocument,
  userId: string,
) {
  // Serialize writers of this adapter's draft: without a draft there is no row to lock, so a
  // concurrent insert would hit the one-draft unique index.
  await tx
    .select({ id: adapter.id })
    .from(adapter)
    .where(eq(adapter.id, adapterId))
    .for("update");
  const [updated] = await tx
    .update(adapterVersion)
    .set({ document, digest: documentDigest(document) })
    .where(
      and(
        eq(adapterVersion.adapterId, adapterId),
        eq(adapterVersion.status, "draft"),
      ),
    )
    .returning();
  if (updated) return updated;
  const [created] = await tx
    .insert(adapterVersion)
    .values({
      id: crypto.randomUUID(),
      ...scope,
      adapterId,
      status: "draft",
      document,
      digest: documentDigest(document),
      createdBy: userId,
    })
    .returning();
  if (!created) throw new Error("adapter_version insert returned no row");
  return created;
}

/** Reads `{ document }` from the body; 422 for a document that is not a storable JSON object. */
export async function readDraftBody(
  event: Parameters<typeof requirePermission>[0],
): Promise<AdapterDocument> {
  const parsed = adapterDraftBodySchema.safeParse(await readBody(event));
  if (!parsed.success) {
    throw createError({
      statusCode: 422,
      statusMessage: "Invalid adapter document",
      data: { errors: parsed.error.issues.map((i) => i.message) },
    });
  }
  return parsed.data.document;
}
