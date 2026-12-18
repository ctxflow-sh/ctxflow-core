import {
  createError,
  defineEventHandler,
  getQuery,
  getValidatedRouterParams,
  setResponseHeader,
  setResponseHeaders,
} from "h3";
import { notFound, validation } from "../../../../errors";
import { toPublicIssues } from "../../../../orpc/infra/issues";
import { requirePermission } from "../../../../http/require-permission";
import {
  csvRecord,
  EXPORT_EVENT_COLUMNS,
  EXPORT_TEXT_COLUMNS,
  exportParamsSchema,
  exportQuerySchema,
  type ExportLine,
  type ExportManifestLine,
} from "#shared/project-export";
import { nextUtcDayStart, retryAfterSeconds } from "#shared/limits";
import {
  eventPages,
  openExport,
  textPages,
  type ExportCut as Cut,
  type ExportScope as Ctx,
} from "../../../../export/export.service";
import { consumeDaily } from "../../../../limits";
import { log } from "../../../../log";
import { holdUntilSettled } from "../../../../utils/request-scope";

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
  // A service key limited to another project sees no such project.
  if (ctx.projectId !== undefined && ctx.projectId !== projectId) {
    throw notFound("Project not found");
  }
  // An invalid query is a VALIDATION error (400, `data.issues`), like every /api/v1 procedure.
  const parsed = exportQuerySchema.safeParse(getQuery(event));
  if (!parsed.success) throw validation(toPublicIssues(parsed.error.issues));
  const query = parsed.data;
  const scope: Ctx = { tenantId: ctx.tenantId, projectId };
  const exportedAt = new Date();
  const { manifest, cut } = await openExport(scope, exportedAt);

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
