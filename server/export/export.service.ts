import type {
  ExportEventLine,
  ExportManifestLine,
  ExportTextLine,
} from "#shared/project-export";
import { EXPORT_FORMAT_VERSION } from "#shared/project-export";
import { notFound } from "../errors";
import { TOMBSTONE_PAYLOAD } from "../ledger";
import { withTenant, type Tx } from "../utils/tenant";
import * as exportRepo from "./export.repo";
import type { ExportScope } from "./export.repo";

export type { ExportScope };

/** Rows per page: one short read-only transaction each. */
const PAGE_SIZE = 1000;

/** Highest ledger `seq` per environment when the export started: rows after it are not exported. */
export type ExportCut = ReadonlyMap<string, number>;

/** Reads one page inside its own snapshot transaction (RLS on: tenant and project set). */
function page<T>(scope: ExportScope, fn: (uow: Tx) => Promise<T>): Promise<T> {
  return withTenant(scope, fn, { projectId: scope.projectId, snapshot: true });
}

/**
 * The manifest of a project and the `seq` cut of each environment, in one snapshot. Throws
 * `NOT_FOUND` when the tenant has no such project.
 */
export function openExport(
  scope: ExportScope,
  exportedAt: Date,
): Promise<{ manifest: ExportManifestLine; cut: ExportCut }> {
  return page(scope, async (uow) => {
    const found = await exportRepo.findProject(
      uow,
      scope.tenantId,
      scope.projectId,
    );
    if (!found) throw notFound("Project not found");
    const environments = await exportRepo.listEnvironments(
      uow,
      scope.tenantId,
      scope.projectId,
    );
    const cut = await exportRepo.maxSeqByEnvironment(
      uow,
      scope.tenantId,
      scope.projectId,
    );
    const manifest: ExportManifestLine = {
      type: "manifest",
      format_version: EXPORT_FORMAT_VERSION,
      project: found,
      environments,
      exported_at: exportedAt.toISOString(),
    };
    return { manifest, cut };
  });
}

/**
 * The traces of a pending end-user erasure among `rows` (hidden, not yet erased), with the time of
 * the request: the export must not show what the app hides.
 */
async function hiddenOf(
  scope: ExportScope,
  environmentId: string,
  rows: readonly { traceId: string | null }[],
): Promise<Map<string, Date>> {
  const traceIds = [
    ...new Set(rows.flatMap((r) => (r.traceId === null ? [] : [r.traceId]))),
  ];
  if (traceIds.length === 0) return new Map();
  return page(scope, (uow) =>
    exportRepo.hiddenTraces(
      uow,
      scope.tenantId,
      scope.projectId,
      environmentId,
      traceIds,
    ),
  );
}

/** Pages of the ledger rows of one environment, by `seq`. */
export async function* eventPages(
  scope: ExportScope,
  environmentId: string,
  cut: ExportCut,
): AsyncGenerator<ExportEventLine[]> {
  let after = 0;
  for (;;) {
    const rows = await page(scope, (uow) =>
      exportRepo.eventsAfter(
        uow,
        scope,
        environmentId,
        after,
        cut.get(environmentId) ?? 0,
        PAGE_SIZE,
      ),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.seq;
    const hidden = await hiddenOf(scope, environmentId, rows);
    yield rows.map((r): ExportEventLine => {
      // A tombstone, or a row of a pending erasure shown as one: never the payload or the ids.
      const hiddenAt =
        r.redactedAt ??
        (r.traceId === null ? undefined : hidden.get(r.traceId));
      return {
        type: "event",
        environment_id: r.environmentId,
        seq: r.seq,
        kind: r.kind,
        received_at: r.receivedAt.toISOString(),
        event_time: hiddenAt ? null : (r.eventTime?.toISOString() ?? null),
        trace_id: hiddenAt ? null : r.traceId,
        span_id: hiddenAt ? null : r.spanId,
        payload: hiddenAt ? TOMBSTONE_PAYLOAD : r.payload,
        hash: r.hash,
        prev_hash: r.prevHash,
        content_hash: r.contentHash,
        redacted_at: hiddenAt?.toISOString() ?? null,
      };
    });
    if (rows.length < PAGE_SIZE) return;
  }
}

/** Pages of the `span_text` rows of one environment, by row id (append order). */
export async function* textPages(
  scope: ExportScope,
  environmentId: string,
  cut: ExportCut,
): AsyncGenerator<ExportTextLine[]> {
  let after = 0;
  for (;;) {
    const rows = await page(scope, (uow) =>
      exportRepo.textAfter(
        uow,
        scope,
        environmentId,
        after,
        cut.get(environmentId) ?? 0,
        PAGE_SIZE,
      ),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.id;
    const hidden = await hiddenOf(scope, environmentId, rows);
    yield rows
      .filter((r) => !hidden.has(r.traceId))
      .map((r) => ({
        type: "text",
        environment_id: r.environmentId,
        seq: r.seq,
        trace_id: r.traceId,
        span_id: r.spanId,
        location: r.location,
        position: r.position,
        key: r.key,
        value: r.value,
        bytes: r.bytes,
        truncated: r.truncated,
        received_at: r.receivedAt.toISOString(),
        expired_at: r.expiredAt?.toISOString() ?? null,
      }));
    if (rows.length < PAGE_SIZE) return;
  }
}
