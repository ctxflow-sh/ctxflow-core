import { and, asc, eq, gt } from "drizzle-orm";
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
  environment,
  evidenceEvent,
  project,
  spanText,
} from "../../../db/schema";
import { background } from "../../../utils/request-scope";

/** Rows per page: one short read-only transaction each. */
const PAGE_SIZE = 1000;

interface Ctx {
  tenantId: string;
  projectId: string;
}

/** Reads one page inside its own snapshot transaction (RLS on: tenant and project set). */
function page<T>(
  ctx: Ctx,
  fn: Parameters<typeof withTenant<T>>[1],
): Promise<T> {
  return withTenant(ctx, fn, { projectId: ctx.projectId, snapshot: true });
}

/** Pages of the ledger rows of one environment, by `seq`. */
async function* eventPages(
  ctx: Ctx,
  environmentId: string,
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
          ),
        )
        .orderBy(asc(evidenceEvent.seq))
        .limit(PAGE_SIZE),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.seq;
    yield rows.map((r) => ({
      type: "event",
      environment_id: r.environmentId,
      seq: r.seq,
      kind: r.kind,
      received_at: r.receivedAt.toISOString(),
      event_time: r.eventTime?.toISOString() ?? null,
      trace_id: r.traceId,
      span_id: r.spanId,
      payload: r.payload,
      hash: r.hash,
      prev_hash: r.prevHash,
      content_hash: r.contentHash,
    }));
    if (rows.length < PAGE_SIZE) return;
  }
}

/** Pages of the `span_text` rows of one environment, by row id (append order). */
async function* textPages(
  ctx: Ctx,
  environmentId: string,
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
          ),
        )
        .orderBy(asc(spanText.id))
        .limit(PAGE_SIZE),
    );
    const last = rows.at(-1);
    if (last === undefined) return;
    after = last.id;
    yield rows.map((r) => ({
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
  write: WriteText,
): Promise<void> {
  const counts = { event: 0, text: 0 };
  await write(ndjson([manifest]));
  for (const env of manifest.environments) {
    for await (const lines of eventPages(scope, env.id)) {
      counts.event += lines.length;
      await write(ndjson(lines));
    }
    for await (const lines of textPages(scope, env.id)) {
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
  write: WriteText,
): Promise<void> {
  const header = (columns: readonly string[]) =>
    write(`${columns.join(",")}\r\n`);
  if (type === "events") {
    await header(EXPORT_EVENT_COLUMNS);
    for (const env of environments) {
      for await (const rows of eventPages(scope, env.id)) {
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
    for await (const rows of textPages(scope, env.id)) {
      await write(rows.map((r) => csvRecord(r, EXPORT_TEXT_COLUMNS)).join(""));
    }
  }
}

/**
 * Exports a project (spec 0.4.0 "Exportación"). Default: NDJSON with a manifest, the ledger rows
 * and the text rows of each environment, and an `end` line with the counts. `format=csv&type=events|text`:
 * one table as CSV (RFC 4180, header row). Streamed page by page (1,000 rows, one short snapshot
 * transaction each), never buffered. The ledger is the source of truth; derived tables are not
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
  const manifest = await page(scope, async (tx) => {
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
    const line: ExportManifestLine = {
      type: "manifest",
      format_version: EXPORT_FORMAT_VERSION,
      project: found,
      environments,
      exported_at: exportedAt.toISOString(),
    };
    return line;
  });

  const { readable, writable } = new TransformStream<Uint8Array, Uint8Array>();
  const writer = writable.getWriter();
  const encoder = new TextEncoder();
  const writeText = async (text: string): Promise<void> => {
    await writer.ready; // backpressure: wait for the client to drain
    await writer.write(encoder.encode(text));
  };

  // Started here, so it keeps the request scope (the per-request DB client on Workers); `background`
  // holds that scope open until the stream ends.
  const produce = (async () => {
    try {
      if (query.format === "csv") {
        await writeCsv(query.type, scope, manifest.environments, writeText);
      } else {
        await writeNdjson(scope, manifest, writeText);
      }
      await writer.close();
    } catch (error) {
      // No `end` line: the client sees a broken download, never a file that looks complete.
      await writer.abort(error).catch(() => {});
    }
  })();
  background(produce);

  const day = exportedAt.toISOString().slice(0, 10);
  const { slug } = manifest.project;
  const [contentType, filename] =
    query.format === "csv"
      ? ["text/csv; charset=utf-8", `${slug}-${query.type}-${day}.csv`]
      : ["application/x-ndjson", `${slug}-${day}.ndjson`];
  setResponseHeaders(event, {
    "content-type": contentType,
    "content-disposition": `attachment; filename="${filename}"`,
    "cache-control": "no-store",
  });
  return readable;
});
