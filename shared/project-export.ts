import { z } from "zod";

/** Version of the export format; bump it when a line changes in a way readers must know. */
export const EXPORT_FORMAT_VERSION = 1;

/** Params of `GET /api/projects/:projectId/export`. */
export const exportParamsSchema = z.object({ projectId: z.string().min(1) });

/** First line: the format version, the project, its environments and when the export started. */
const exportManifestLineSchema = z.object({
  type: z.literal("manifest"),
  format_version: z.literal(EXPORT_FORMAT_VERSION),
  project: z.object({ id: z.string(), name: z.string(), slug: z.string() }),
  environments: z.array(z.object({ id: z.string(), name: z.string() })),
  exported_at: z.iso.datetime(),
});

/** One row of the evidence ledger, as stored (hashes included, so the chain can be verified). */
const exportEventLineSchema = z.object({
  type: z.literal("event"),
  environment_id: z.string(),
  seq: z.number().int(),
  kind: z.string(),
  received_at: z.iso.datetime(),
  event_time: z.iso.datetime().nullable(),
  trace_id: z.string().nullable(),
  span_id: z.string().nullable(),
  /** Any JSON value, as stored (jsonb); never undefined. */
  payload: z.custom<unknown>((v) => v !== undefined),
  hash: z.string(),
  prev_hash: z.string().nullable(),
  content_hash: z.string(),
  /**
   * Set on a tombstone (end-user erasure): `payload` is `{"redacted": true}` and
   * `trace_id`, `span_id` and `event_time` are null; `hash`, `content_hash`, `seq` and
   * `received_at` are the original ones, so the chain still verifies. A row of an erasure that is
   * still in its grace period is exported the same way, with the time of the request.
   */
  redacted_at: z.iso.datetime().nullable(),
});

/** One row of `span_text`. `value` is null once the text expired or was not kept. */
const exportTextLineSchema = z.object({
  type: z.literal("text"),
  environment_id: z.string(),
  seq: z.number().int(),
  trace_id: z.string(),
  span_id: z.string(),
  location: z.string(),
  position: z.number().int(),
  key: z.string(),
  value: z.string().nullable(),
  bytes: z.number().int(),
  truncated: z.boolean(),
  received_at: z.iso.datetime(),
  expired_at: z.iso.datetime().nullable(),
});

/** Last line: how many lines of each type were written. A file without it is incomplete. */
const exportEndLineSchema = z.object({
  type: z.literal("end"),
  counts: z.object({
    event: z.number().int().nonnegative(),
    text: z.number().int().nonnegative(),
  }),
});

/** Any line of the export (NDJSON, one JSON object per line). */
export const exportLineSchema = z.discriminatedUnion("type", [
  exportManifestLineSchema,
  exportEventLineSchema,
  exportTextLineSchema,
  exportEndLineSchema,
]);

export type ExportManifestLine = z.infer<typeof exportManifestLineSchema>;
export type ExportEventLine = z.infer<typeof exportEventLineSchema>;
export type ExportTextLine = z.infer<typeof exportTextLineSchema>;
export type ExportLine = z.infer<typeof exportLineSchema>;

/** Query of `GET /api/projects/:projectId/export`: NDJSON by default; CSV needs the table. */
export const exportQuerySchema = z
  .object({
    format: z.enum(["ndjson", "csv"]).default("ndjson"),
    type: z.enum(["events", "text"]).optional(),
  })
  .refine((q) => q.format !== "csv" || q.type !== undefined, {
    message: "format=csv requires type=events|text",
    path: ["type"],
  });

/** CSV header of `type=events`: the fields of an `event` line, in order. */
export const EXPORT_EVENT_COLUMNS = [
  "environment_id",
  "seq",
  "kind",
  "received_at",
  "event_time",
  "trace_id",
  "span_id",
  "hash",
  "prev_hash",
  "content_hash",
  "redacted_at",
  "payload",
] as const satisfies readonly (keyof ExportEventLine)[];

/** CSV header of `type=text`: the fields of a `text` line, in order. */
export const EXPORT_TEXT_COLUMNS = [
  "environment_id",
  "seq",
  "trace_id",
  "span_id",
  "location",
  "position",
  "key",
  "value",
  "bytes",
  "truncated",
  "received_at",
  "expired_at",
] as const satisfies readonly (keyof ExportTextLine)[];

/**
 * One CSV field (RFC 4180): quoted when it holds a quote, comma, CR or LF; null is empty. A text
 * (a string, or the string form of any other value but a number) that starts with `=`, `+`, `-`,
 * `@`, TAB or CR, after any leading spaces, tabs, CR or LF, is prefixed with `'` so a spreadsheet
 * does not run it as a formula (CSV injection). Numbers are exported as they are. The prefix
 * changes the value, so CSV is for reading and NDJSON is the lossless format.
 */
function csvField(value: unknown): string {
  if (value === null || value === undefined) return "";
  let text =
    typeof value === "string" ||
    typeof value === "number" ||
    typeof value === "boolean"
      ? String(value)
      : JSON.stringify(value);
  // Numbers are exported as they are: they cannot carry a formula.
  if (
    typeof value !== "number" &&
    (/^[=+\-@\t\r]/.test(text) || /^[=+\-@]/.test(text.trimStart()))
  ) {
    text = `'${text}`;
  }
  return /[",\r\n]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text;
}

/** One CSV record of `row` in `columns` order, CRLF-terminated; objects become JSON strings. */
export function csvRecord<T extends object>(
  row: T,
  columns: readonly (keyof T)[],
): string {
  return `${columns.map((c) => csvField(row[c])).join(",")}\r\n`;
}
