/** The URL of the trace explorer: which of its params are valid, and the form each URL is rewritten to. */
import { z } from "zod";
import {
  zGetTraceQuery,
  zListSpansQuery,
  zListTracesQuery,
} from "@/generated/api/zod.gen";
import { SCORE_FILTER_KEYS } from "@/lib/scores";

/** The params of the list in the URL (filters, sort and page); the range (`range`, `from`, `to`) is the picker's and is kept apart. */
export const LIST_PARAMS = [
  "q",
  "service",
  "status",
  "sort",
  "limit",
  "cursor",
  ...SCORE_FILTER_KEYS,
] as const;
/** The params that are numbers in the contract. */
export const NUMERIC_PARAMS: readonly string[] = [
  "limit",
  "scoreMin",
  "scoreMax",
];
function validSortOrFilter(
  key: (typeof LIST_PARAMS)[number],
  value: string,
  tab: string | undefined,
) {
  const schema =
    key === "sort" && tab === "spans"
      ? zListSpansQuery.shape.sort
      : zListTracesQuery.shape[key];
  // The URL holds text; some params are numbers in the contract.
  return schema.safeParse(NUMERIC_PARAMS.includes(key) ? Number(value) : value)
    .success;
}
/**
 * The range params that stay in the URL: a preset, or a pair of bounds the picker accepts
 * (`customRange`). Else both bounds go, and `dateNotice` says why.
 */
function rangeParams(
  raw: Record<string, string>,
  customRange: boolean,
): { query: Record<string, string>; dateNotice?: string } {
  const { from, to, range } = raw;
  const query: Record<string, string> = range === undefined ? {} : { range };
  if (from === undefined && to === undefined) return { query };
  if (from === undefined || to === undefined)
    return { query, dateNotice: "was incomplete" };
  return customRange
    ? { query: { from, to } }
    : { query, dateNotice: "was not valid" };
}
function canonicalFilters(raw: Record<string, string>) {
  const next: Record<string, string> = {};
  let changedBinding = false;
  for (const key of LIST_PARAMS) {
    const value = raw[key];
    const valid = value && validSortOrFilter(key, value, raw.tab);
    if (
      valid &&
      !(key === "limit" && !["10", "25", "50", "100"].includes(value))
    )
      next[key] = value;
    else if (value !== undefined && key !== "cursor") changedBinding = true;
  }
  // The other score params mean nothing without their field.
  if (next.scoreFieldId === undefined)
    for (const key of SCORE_FILTER_KEYS) Reflect.deleteProperty(next, key);
  return { next, changedBinding };
}
/** A time in the URL: ISO 8601, with a `Z` or an offset (the API takes both; the generated schema allows `Z` only). */
const URL_TIME = z.iso.datetime({ offset: true });
/** The window a cursor was issued for, when the URL pins it and it is a valid one. */
export function pinnedWindow(
  raw: Record<string, string>,
): { from: string; to: string } | null {
  const from = raw.windowFrom;
  const to = raw.windowTo;
  return from &&
    to &&
    URL_TIME.safeParse(from).success &&
    URL_TIME.safeParse(to).success &&
    Date.parse(to) > Date.parse(from)
    ? { from, to }
    : null;
}
/** Longest `trace` param kept: a ref is 22 characters; a longer one names nothing. */
const MAX_TRACE_PARAM = 64;
/** The `trace` (and its `span`) of the URL when they can name one: a span without a trace goes. */
function openedParams(raw: Record<string, string>): Record<string, string> {
  if (!raw.trace || raw.trace.length > MAX_TRACE_PARAM) return {};
  const span = zGetTraceQuery.shape.span.safeParse(raw.span || undefined);
  return {
    trace: raw.trace,
    ...(span.success && span.data ? { span: span.data } : {}),
  };
}
/**
 * The query the URL `raw` is rewritten to. `customRange` says that the picker took its bounds;
 * `dateNotice` is there only when they were dropped.
 */
export function canonicalize(
  raw: Record<string, string>,
  customRange: boolean,
): { query: Record<string, string>; dateNotice?: string } {
  const result = canonicalFilters(raw);
  const range = rangeParams(raw, customRange);
  const next = { ...result.next, ...range.query };
  let changedBinding = result.changedBinding;
  if (next.sort === "newest") delete next.sort;
  if (next.limit === "25") delete next.limit;
  Object.assign(next, openedParams(raw));
  if (raw.tab === "spans") next.tab = "spans";
  else if (raw.tab !== undefined && raw.tab !== "traces") changedBinding = true;
  const pins = pinnedWindow(raw);
  if (pins && next.cursor && !changedBinding) {
    next.windowFrom = pins.from;
    next.windowTo = pins.to;
  } else if (raw.windowFrom || raw.windowTo) changedBinding = true;
  if (changedBinding) delete next.cursor;
  else if (
    next.cursor &&
    raw.cursor_trail !== undefined &&
    raw.cursor_trail.length <= 10000
  )
    next.cursor_trail = raw.cursor_trail;
  return { query: next, dateNotice: range.dateNotice };
}
/** Orders query entries as the default sort does: by the UTF-16 code units of their text. */
const byEntry = (a: [string, string], b: [string, string]): number => {
  const x = String(a);
  const y = String(b);
  if (x < y) return -1;
  return x > y ? 1 : 0;
};
/** Whether two queries hold the same params with the same values, in any order. */
export function sameQuery(
  a: Record<string, string>,
  b: Record<string, string>,
): boolean {
  return (
    JSON.stringify(Object.entries(a).sort(byEntry)) ===
    JSON.stringify(Object.entries(b).sort(byEntry))
  );
}
