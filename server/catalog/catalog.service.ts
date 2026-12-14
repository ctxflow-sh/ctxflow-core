import type {
  CatalogChunk,
  CatalogPage,
  DocumentsPage,
  catalogQuerySchema,
} from "#shared/catalog";
import type { z } from "zod";
import { versionFactsOf } from "../analytics/display-facts.repo";
import { notFound } from "../errors";
import { decodeCountCursor } from "../utils/page";
import { withTenant } from "../utils/tenant";
import type { TenantContext } from "../utils/tenant-context";
import { versionKey } from "#shared/version-key";
import * as catalogRepo from "./catalog.repo";
import type { CatalogCursor } from "./catalog.repo";
import { catalogPage, toCounts } from "./catalog.rules";

type CatalogQuery = z.infer<typeof catalogQuerySchema>;

/**
 * Common start of the catalog use cases: 404 unless the project (and the environment, when given)
 * belongs to the caller's tenant, then the decoded cursor (VALIDATION for an invalid one).
 */
async function start(
  ctx: TenantContext,
  projectId: string,
  query: CatalogQuery,
): Promise<CatalogCursor | null> {
  const found = await withTenant(
    ctx,
    (uow) =>
      catalogRepo.projectVisible(
        uow,
        ctx.tenantId,
        projectId,
        query.environment,
      ),
    { projectId },
  );
  if (!found) throw notFound("Project not found");
  return query.cursor === undefined ? null : decodeCountCursor(query.cursor);
}

/** A page of the documents (sources) retrieved in a project, with the coverage of the consulted set. */
export async function listDocuments(
  ctx: TenantContext,
  projectId: string,
  query: CatalogQuery,
): Promise<DocumentsPage> {
  const after = await start(ctx, projectId, query);
  const { rows, versions, titles } = await withTenant(
    ctx,
    (uow) =>
      catalogRepo.documentsPage(uow, ctx.tenantId, projectId, query, after),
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
          : versionFactsOf(versions.get(r.source_key), versionKey(v, null)),
      ),
      ...toCounts(r),
    })),
    nextCursor,
    coverage: {
      retrieved: cov.cov_retrieved,
      withoutSource: cov.cov_without_source,
    },
  };
}

/** A page of the chunks of one document (a source id, or the unknown source). */
export async function listChunks(
  ctx: TenantContext,
  projectId: string,
  query: CatalogQuery & { source?: string },
): Promise<CatalogPage<CatalogChunk>> {
  const after = await start(ctx, projectId, query);
  const rows = await withTenant(
    ctx,
    (uow) => catalogRepo.chunksPage(uow, ctx.tenantId, projectId, query, after),
    { projectId, snapshot: true },
  );
  const { page, nextCursor } = catalogPage(rows, query.limit, after);
  return {
    items: page.map((r) => ({
      itemRef: r.item_ref,
      kind: r.kind,
      ...toCounts(r),
    })),
    nextCursor,
  };
}
