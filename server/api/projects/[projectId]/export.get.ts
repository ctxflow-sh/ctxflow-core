import {
  createError,
  defineEventHandler,
  getValidatedQuery,
  getValidatedRouterParams,
  setResponseHeader,
  setResponseHeaders,
} from "h3";
import { requirePermission } from "../../../utils/require-permission";
import { dbOf, withTenant } from "../../../utils/tenant";
import type { TenantTx } from "../../../utils/tenant";
import { and, asc, eq, gt, inArray, lte, max } from "drizzle-orm";
import {
  EXPORT_FORMAT_VERSION,
  csvRecord,
  EXPORT_EVENT_COLUMNS,
  EXPORT_TEXT_COLUMNS,
  exportParamsSchema,
  exportQuerySchema,
  type ExportEventLine,
  type ExportLine,
  type ExportManifestLine,
  type ExportTextLine,
} from "#shared/project-export";
import {
  endUserErasure,
  endUserErasureTrace,
  environment,
  evidenceEvent,
  project,
  spanText,
} from "../../../db/schema";
import { nextUtcDayStart, retryAfterSeconds } from "#shared/limits";
import { consumeDaily } from "../../../limits";
import { TOMBSTONE_PAYLOAD } from "../../../ledger";
import { log } from "../../../log";
import { holdUntilSettled } from "../../../utils/request-scope";

/** Rows per page: one short read-only transaction each. */
const PAGE_SIZE = 1000;

interface Ctx {
  tenantId: string;
  projectId: string;
}

/** Highest ledger `seq` per environment when the export started: rows after it are not exported. */
type Cut = ReadonlyMap<string, number>;

/** Reads one page inside its own snapshot transaction (RLS on: tenant and project set). */
function page<T>(ctx: Ctx, fn: (tx: TenantTx) => Promise<T>): Promise<T> {
  return withTenant(ctx, (uow) => fn(dbOf(uow)), {
    projectId: ctx.projectId,
    snapshot: true,
  });
}

/**
 * The traces of a pending end-user erasure among `traceIds` (hidden, not yet erased), with the
 * time of the request: the export must not show what the app hides.
 */
async function hiddenTraces(
  ctx: Ctx,
  environmentId: string,
  traceIds: readonly string[],
): Promise<Map<string, Date>> {
  if (traceIds.length === 0) return new Map();
  const rows = await page(ctx, (tx) =>
    tx
      .select({
        traceId: endUserErasureTrace.traceId,
        requestedAt: endUserErasure.requestedAt,
      })
      .from(endUserErasureTrace)
      .innerJoin(
        endUserErasure,
        eq(endUserErasure.id, endUserErasureTrace.erasureId),
      )
      .where(
        and(
          eq(endUserErasureTrace.tenantId, ctx.tenantId),
          eq(endUserErasureTrace.projectId, ctx.projectId),
          eq(endUserErasureTrace.environmentId, environmentId),
          inArray(endUserErasureTrace.traceId, [...traceIds]),
        ),
      ),
  );
  return new Map(rows.map((r) => [r.traceId, r.requestedAt]));
}

/** The ids of the traces of `rows`. */
const tracesOf = (rows: readonly { traceId: string | null }[]): string[] => [
  ...new Set(rows.flatMap((r) => (r.traceId === null ? [] : [r.traceId]))),
];

/** Pages of the ledger rows of one environment, by `seq`. */
async function* eventPages(
  ctx: Ctx,
  environmentId: string,
  cut: Cut,
): AsyncGenerator<ExportEventLine[]> {
  let after = 0;
  for (;;) {
    const rows = await page(ctx, (tx) =>
      tx
        .select()
        .from(evidenceEvent)
        .where(
          and(
            eq(evidenceEvent.tenantId, ctx.tenantId),
            eq(evidenceEvent.projectId, ctx.projectId),
            eq(evidenceEvent.environmentId, environmentId),
            gt(evidenceEvent.seq, after),
            lte(evidenceEvent.seq, cut.get(environmentId) ?? 0),
          ),
        )
        .orderBy(asc(evidenceEvent.seq))
        .limit(PAGE_SIZE),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.seq;
    const hidden = await hiddenTraces(ctx, environmentId, tracesOf(rows));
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
async function* textPages(
  ctx: Ctx,
  environmentId: string,
  cut: Cut,
): AsyncGenerator<ExportTextLine[]> {
  let after = 0;
  for (;;) {
    const rows = await page(ctx, (tx) =>
      tx
        .select()
        .from(spanText)
        .where(
          and(
            eq(spanText.tenantId, ctx.tenantId),
            eq(spanText.projectId, ctx.projectId),
            eq(spanText.environmentId, environmentId),
            gt(spanText.id, after),
            lte(spanText.seq, cut.get(environmentId) ?? 0),
          ),
        )
        .orderBy(asc(spanText.id))
        .limit(PAGE_SIZE),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.id;
    const hidden = await hiddenTraces(ctx, environmentId, tracesOf(rows));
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

/** NDJSON text of `lines`: one JSON object per line. */
const ndjson = (lines: readonly ExportLine[]): string =>
  lines.map((l) => `${JSON.stringify(l)}\n`).join("");

type WriteText = (text: string) => Promise<void>;

/** Streams the manifest, each environment's events and text, then the `end` line with the counts. */
async function writeNdjson(
  scope: Ctx,
  manifest: ExportManifestLine,
  cut: Cut,
  write: WriteText,
): Promise<void> {
  const counts = { event: 0, text: 0 };
  await write(ndjson([manifest]));
  for (const env of manifest.environments) {
    for await (const lines of eventPages(scope, env.id, cut)) {
      counts.event += lines.length;
      await write(ndjson(lines));
    }
    for await (const lines of textPages(scope, env.id, cut)) {
      counts.text += lines.length;
      await write(ndjson(lines));
    }
  }
  await write(ndjson([{ type: "end", counts }]));
}

/** Streams one table (`events` or `text`) of every environment as CSV under one header row. */
async function writeCsv(
  type: "events" | "text" | undefined,
  scope: Ctx,
  environments: ExportManifestLine["environments"],
  cut: Cut,
  write: WriteText,
): Promise<void> {
  const header = (columns: readonly string[]) =>
    write(`${columns.join(",")}\r\n`);
  if (type === "events") {
    await header(EXPORT_EVENT_COLUMNS);
    for (const env of environments) {
      for await (const rows of eventPages(scope, env.id, cut)) {
        await write(
          rows
            .map((r) =>
              csvRecord(
                { ...r, payload: JSON.stringify(r.payload) },
                EXPORT_EVENT_COLUMNS,
              ),
            )
            .join(""),
        );
      }
    }
    return;
  }
  await header(EXPORT_TEXT_COLUMNS);
  for (const env of environments) {
    for await (const rows of textPages(scope, env.id, cut)) {
      await write(rows.map((r) => csvRecord(r, EXPORT_TEXT_COLUMNS)).join(""));
    }
  }
}

/**
 * Exports a project. Default: NDJSON with a manifest, the ledger rows
 * and the text rows of each environment, and an `end` line with the counts. `format=csv&type=events|text`:
 * one table as CSV (RFC 4180, header row). Streamed page by page (1,000 rows, one short snapshot
 * transaction each), never buffered. The ledger is the source of truth; the `span` tables are not
 * exported. Line contract: `shared/project-export.ts`.
 */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["export"] });
  const { projectId } = await getValidatedRouterParams(
    event,
    exportParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, exportQuerySchema.parse);
  const scope: Ctx = { tenantId: ctx.tenantId, projectId };
  const exportedAt = new Date();
  const { manifest, cut } = await page(scope, async (tx) => {
    const [found] = await tx
      .select({ id: project.id, name: project.name, slug: project.slug })
      .from(project)
      .where(
        and(eq(project.tenantId, ctx.tenantId), eq(project.id, projectId)),
      );
    if (!found) {
      throw createError({
        statusCode: 404,
        statusMessage: "Project not found",
      });
    }
    const environments = await tx
      .select({ id: environment.id, name: environment.name })
      .from(environment)
      .where(
        and(
          eq(environment.tenantId, ctx.tenantId),
          eq(environment.projectId, projectId),
        ),
      )
      .orderBy(asc(environment.createdAt), asc(environment.id));
    const maxima = await tx
      .select({
        environmentId: evidenceEvent.environmentId,
        seq: max(evidenceEvent.seq),
      })
      .from(evidenceEvent)
      .where(
        and(
          eq(evidenceEvent.tenantId, ctx.tenantId),
          eq(evidenceEvent.projectId, projectId),
        ),
      )
      .groupBy(evidenceEvent.environmentId);
    const cut: Cut = new Map(maxima.map((m) => [m.environmentId, m.seq ?? 0]));
    const line: ExportManifestLine = {
      type: "manifest",
      format_version: EXPORT_FORMAT_VERSION,
      project: found,
      environments,
      exported_at: exportedAt.toISOString(),
    };
    return { manifest: line, cut };
  });

  // `export.per_day`: counted once the project is known and the stream is about to start. A stream
  // that fails afterwards still counts (it read the data; retries must not bypass the limit).
  if (!(await consumeDaily(ctx.tenantId, "export.per_day", exportedAt))) {
    setResponseHeader(
      event,
      "retry-after",
      retryAfterSeconds(exportedAt, nextUtcDayStart(exportedAt)),
    );
    throw createError({
      statusCode: 429,
      statusMessage: "Too Many Requests",
      message:
        "Daily export limit reached for this organization. Try again after 00:00 UTC.",
    });
  }

  const { readable, writable } = new TransformStream<Uint8Array, Uint8Array>();
  const writer = writable.getWriter();
  const encoder = new TextEncoder();
  const writeText = async (text: string): Promise<void> => {
    await writer.ready; // backpressure: wait for the client to drain
    await writer.write(encoder.encode(text));
  };

  // Started here, so it keeps the request scope (the per-request DB client on Workers); `holdUntilSettled`
  // holds that scope open until the stream ends, without the wall-time limit of background work.
  const produce = (async () => {
    try {
      if (query.format === "csv") {
        await writeCsv(
          query.type,
          scope,
          manifest.environments,
          cut,
          writeText,
        );
      } else {
        await writeNdjson(scope, manifest, cut, writeText);
      }
      await writer.close();
    } catch (error) {
      log.error(
        "export: stream failed",
        { tenantId: scope.tenantId, projectId: scope.projectId },
        error,
      );
      // No `end` line: the client sees a broken download, never a file that looks complete.
      await writer.abort(error).catch(() => {});
    }
  })();
  holdUntilSettled(produce);

  const day = exportedAt.toISOString().slice(0, 10);
  const { slug } = manifest.project;
  const [contentType, filename] =
    query.format === "csv"
      ? ["text/csv; charset=utf-8", `${slug}-${query.type}-${day}.csv`]
      : ["application/x-ndjson", `${slug}-${day}.ndjson`];
  setResponseHeaders(event, {
    "content-type": contentType,
    "content-disposition": `attachment; filename="${filename}"`,
  });
  return readable;
});
