/**
 * Pure rules of the trace and span reads: cursor parsing and binding, the time window, the sort
 * keys, the page shape and how the driver's rows are read back. No I/O: `trace.repo.ts` runs the
 * SQL, `trace.service.ts` orchestrates.
 */
import { createHash } from "node:crypto";
import { z } from "zod";
import {
  INDEXED_SORTS,
  MAX_TRACE_WINDOW_MS,
  MAX_UNINDEXED_SORT_WINDOW_MS,
  spanSummarySchema,
  traceSummarySchema,
} from "#shared/trace-read";
import type { SpansQuery, TracesQuery, TraceWindow } from "#shared/trace-read";
import { domainError, validation } from "../errors";
import type { LedgerContext } from "../ledger";

/** The 400 of a query or cursor that does not parse or does not match the request. */
const bad = () => validation([], "Invalid trace query");
const refSchema = z.string().regex(/^[A-Za-z0-9_-]{22}$/);
const windowSchema = z
  .object({
    from: z.string().datetime({ offset: true }),
    to: z.string().datetime({ offset: true }),
  })
  .strict();
const legacySchema = z
  .object({
    v: z.literal(1),
    environmentId: z.string(),
    type: z.enum(["span", "trace"]),
    window: windowSchema,
    filters: z.string(),
    sort: z.enum(["newest", "oldest", "duration_desc"]),
    value: z.union([z.string(), z.number().finite(), z.null()]),
    ref: refSchema,
  })
  .strict();
const keySchema = z.discriminatedUnion("kind", [
  z
    .object({
      kind: z.literal("timestamp"),
      value: z.string().datetime({ offset: true }),
    })
    .strict(),
  z
    .object({
      kind: z.literal("number"),
      value: z.number().finite().nullable(),
    })
    .strict(),
  z
    .object({
      kind: z.literal("status"),
      value: z.enum(["error", "ok", "unset"]),
    })
    .strict(),
  z
    .object({
      kind: z.literal("text"),
      fingerprint: z
        .string()
        .regex(/^[0-9a-f]{64}$/)
        .nullable(),
    })
    .strict(),
]);
const v2Schema = z
  .object({
    v: z.literal(2),
    environmentId: z.string(),
    type: z.enum(["span", "trace"]),
    window: windowSchema,
    filterDigest: z.string().regex(/^[0-9a-f]{64}$/),
    sort: z.string(),
    key: keySchema,
    traceRef: refSchema,
    spanRef: refSchema.optional(),
  })
  .strict();
export type Key = z.infer<typeof keySchema>;
export type Sort = SpansQuery["sort"] | TracesQuery["sort"];
/** A cursor of the version 2, as parsed. */
type CursorV2 = z.infer<typeof v2Schema>;
/** A cursor, as parsed. */
type Cursor = z.infer<typeof legacySchema> | CursorV2;
/** A cursor of the version 2 that anchors on a text sort value. */
export type TextCursor = CursorV2 & { key: Extract<Key, { kind: "text" }> };
const hash = (value: string) =>
  createHash("sha256").update(value).digest("hex");
/** The kind of cursor key a sort uses. */
export function kind(sort: Sort): Key["kind"] {
  if (sort === "newest" || sort === "oldest") return "timestamp";
  if (sort.startsWith("name_") || sort.startsWith("service_")) return "text";
  if (sort.startsWith("status_")) return "status";
  return "number";
}
function digest(type: "span" | "trace", query: SpansQuery | TracesQuery) {
  return hash(
    JSON.stringify([
      type,
      query.q ?? null,
      query.service ?? null,
      query.status ?? null,
      query.traceId ?? null,
      ("spanId" in query ? query.spanId : undefined) ?? null,
    ]),
  );
}
function parseCursor(
  cursor: string | undefined,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
): Cursor | undefined {
  const filters = Object.fromEntries(
    Object.entries(query).filter(
      ([key]) => !["cursor", "from", "to", "limit"].includes(key),
    ),
  );
  const binding = JSON.stringify(filters);
  let parsed: Cursor | undefined;
  if (cursor) {
    try {
      if (!/^[A-Za-z0-9_-]+$/.test(cursor)) throw bad();
      const raw: unknown = JSON.parse(
        Buffer.from(cursor, "base64url").toString("utf8"),
      );
      parsed = z.union([legacySchema, v2Schema]).parse(raw);
    } catch {
      throw bad();
    }
    if (
      parsed.environmentId !== chain.environmentId ||
      parsed.type !== type ||
      parsed.sort !== query.sort
    )
      throw bad();
    validateBinding(parsed, binding, query, type);
  }
  return parsed;
}
function validateBinding(
  parsed: Cursor,
  binding: string,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
) {
  if (parsed.v === 1) {
    const validValue =
      parsed.sort === "duration_desc"
        ? parsed.value === null || typeof parsed.value === "number"
        : typeof parsed.value === "string" &&
          Number.isFinite(Date.parse(parsed.value));
    if (parsed.filters !== binding || !validValue) throw bad();
  } else if (
    parsed.filterDigest !== digest(type, query) ||
    parsed.key.kind !== kind(query.sort) ||
    (type === "span") !== Boolean(parsed.spanRef)
  )
    throw bad();
}

/** What `planTraceQuery` decides before any read: the cursor, the window and the filter digest. */
export interface TracePlan {
  type: "span" | "trace";
  cursor: Cursor | undefined;
  window: TraceWindow;
  limit: number;
  filterDigest: string;
}

/**
 * Validates the cursor and the window of a trace or span query (400 `Invalid trace query`, or
 * `SORT_WINDOW_TOO_LONG` for a sort no index serves over more than a day). `now` is the clock.
 */
export function planTraceQuery(
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
  now: Date,
): TracePlan {
  const { from, to, limit } = query;
  const parsed = parseCursor(query.cursor, chain, query, type);
  const window: TraceWindow = {
    from: from
      ? new Date(from).toISOString()
      : (parsed?.window.from ??
        new Date(now.getTime() - 86400000).toISOString()),
    to: to
      ? new Date(to).toISOString()
      : (parsed?.window.to ?? now.toISOString()),
  };
  if (
    parsed &&
    (window.from !== parsed.window.from || window.to !== parsed.window.to)
  )
    throw bad();
  const delta = Date.parse(window.to) - Date.parse(window.from);
  if (!Number.isFinite(delta) || delta <= 0 || delta > MAX_TRACE_WINDOW_MS)
    throw bad();
  if (
    !INDEXED_SORTS.includes(query.sort) &&
    delta > MAX_UNINDEXED_SORT_WINDOW_MS
  )
    throw domainError(
      "SORT_WINDOW_TOO_LONG",
      "This sort needs a window of at most 1 day",
      { code: "sort_window_too_long" },
    );
  return {
    type,
    cursor: parsed,
    window,
    limit,
    filterDigest: digest(type, query),
  };
}

/** The cursor of a plan when it anchors on a text sort value (the value is read from the database). */
export function textCursorOf(plan: TracePlan): TextCursor | undefined {
  const { cursor } = plan;
  return cursor?.v === 2 && cursor.key.kind === "text"
    ? { ...cursor, key: cursor.key }
    : undefined;
}

/** A query ready to read: the plan and the anchor (sort value and ref) the cursor resolved to. */
export interface Prepared {
  window: TraceWindow;
  limit: number;
  value: string | number | null | undefined;
  ref: string | undefined;
  filterDigest: string;
}

/**
 * The anchor of a plan: the sort value and ref the cursor names. `textValue` is the stored text
 * sort value of a text-anchored cursor (see `textCursorOf`); its fingerprint must match the cursor's.
 */
export function anchorOf(
  plan: TracePlan,
  textValue: readonly { value: string | null }[] | undefined,
): Pick<Prepared, "value" | "ref"> {
  const { cursor } = plan;
  if (cursor?.v === 1) return { value: cursor.value, ref: cursor.ref };
  if (cursor?.v !== 2) return { value: undefined, ref: undefined };
  const ref = plan.type === "span" ? cursor.spanRef : cursor.traceRef;
  if (cursor.key.kind !== "text") return { value: cursor.key.value, ref };
  if (
    textValue === undefined ||
    textValue.length !== 1 ||
    (textValue[0]!.value === null ? null : hash(textValue[0]!.value)) !==
      cursor.key.fingerprint
  )
    throw bad();
  return { value: textValue[0]!.value, ref };
}

/** True when `error` (or a cause of it) is Postgres cancelling a statement past `statement_timeout` (57014). */
export function isStatementTimeout(error: unknown): boolean {
  let cause: unknown = error;
  while (typeof cause === "object" && cause !== null) {
    if ("code" in cause && cause.code === "57014") return true;
    cause = "cause" in cause ? cause.cause : undefined;
  }
  return false;
}

/** True for the sorts that read the rows from the lowest value up. */
export function ascending(sort: Sort) {
  return sort === "oldest" || sort.endsWith("_asc");
}

const FRACTION = /\.(\d{1,6})/;
/**
 * A timestamp as ISO 8601 UTC text with at least milliseconds and up to microseconds (`Date` keeps
 * only milliseconds, so the fraction is read from the driver's text).
 */
function isoMicros(v: Date | string): string {
  const iso = new Date(v).toISOString();
  if (v instanceof Date) return iso;
  let digits = (FRACTION.exec(v)?.[1] ?? "").padEnd(6, "0");
  while (digits.length > 3 && digits.endsWith("0"))
    digits = digits.slice(0, -1);
  return `${iso.slice(0, 19)}.${digits}Z`;
}
const dateString = z.union([z.date(), z.string()]).transform(isoMicros);
/** A span as the read returns it: the contract's span with its times as the driver gives them, parsed to ISO 8601. */
export const spanRow = spanSummarySchema.extend({
  startedAt: dateString.nullable(),
  endedAt: dateString.nullable(),
  receivedAt: dateString,
});
export const traceRow = traceSummarySchema.extend({
  firstStartedAt: dateString.nullable(),
  lastEndedAt: dateString.nullable(),
  lastReceivedAt: dateString,
  spanCount: z.coerce.number(),
  errorCount: z.coerce.number(),
  rootCount: z.coerce.number(),
});
export const sortValue = z.union([
  z.date().transform((v) => v.toISOString()),
  z.string(),
  z.number(),
  z.null(),
]);

/** The cursor of the page after the row of `type` that ends it: its sort `key` and its refs. */
export function encodeCursor(
  chain: LedgerContext,
  type: "span" | "trace",
  p: Prepared,
  sort: Sort,
  key: Key,
  traceRef: string,
  spanRef?: string,
) {
  return Buffer.from(
    JSON.stringify({
      v: 2,
      environmentId: chain.environmentId,
      type,
      window: p.window,
      filterDigest: p.filterDigest,
      sort,
      key,
      traceRef,
      ...(spanRef ? { spanRef } : {}),
    }),
  ).toString("base64url");
}
/** The cursor key of the sort value of the last row of a page. */
export function makeKey(sort: Sort, value: string | number | null): Key {
  switch (kind(sort)) {
    case "timestamp":
      return { kind: "timestamp", value: dateString.parse(value) };
    case "number":
      return {
        kind: "number",
        value: z.number().finite().nullable().parse(value),
      };
    case "status":
      return {
        kind: "status",
        value: z.enum(["error", "ok", "unset"]).parse(value),
      };
    case "text":
      return {
        kind: "text",
        fingerprint: value === null ? null : hash(z.string().parse(value)),
      };
  }
}
/** The page of `rows` (read one past `limit`): the items, the window and the cursor of the next page, if any. */
export function pageResult<T>(
  rows: T[],
  limit: number,
  window: TraceWindow,
  cursorFor: (last: T) => string,
) {
  const items = rows.slice(0, limit);
  const last = items.at(-1);
  return {
    items,
    window,
    nextCursor: rows.length > limit && last ? cursorFor(last) : null,
  };
}
