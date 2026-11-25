/**
 * Value helpers shared by the adapters: untrusted attribute values are checked here, so every
 * dialect applies the same bounds.
 */

/** Documents read per span; a document index at or above this is ignored. */
export const MAX_DOC_INDEX = 10_000;

const DOC_INDEX = /^(0|[1-9]\d{0,8})$/;

/** Hex SHA-256 / HMAC-SHA-256 digest as the edge writes it. */
export const SHA256_HEX = /^[0-9a-f]{64}$/;

/** Document index from a key segment: canonical decimal below `MAX_DOC_INDEX`, else undefined. */
export function docIndex(text: string): number | undefined {
  if (!DOC_INDEX.test(text)) return undefined;
  const n = Number(text);
  return n < MAX_DOC_INDEX ? n : undefined;
}

/** A count (tokens): a safe integer of 0 or more, else undefined. */
export function tokenCount(n: number | undefined): number | undefined {
  return n !== undefined && Number.isSafeInteger(n) && n >= 0 ? n : undefined;
}

/** The string, or undefined when it is absent or empty. */
export function nonEmpty(text: string | undefined): string | undefined {
  return text === undefined || text === "" ? undefined : text;
}

/** First non-empty value of the list. */
export function firstNonEmpty(
  ...texts: (string | undefined)[]
): string | undefined {
  for (const t of texts) {
    const v = nonEmpty(t);
    if (v !== undefined) return v;
  }
  return undefined;
}

/**
 * The scalar members of a JSON object as strings (string, number, boolean); undefined when the
 * value is not an object. Feeds `pickC1`, so the JSON-string and key-value-list forms of
 * metadata give the same result.
 */
export function stringifyScalars(
  value: unknown,
): Record<string, string> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(value)) {
    if (typeof v === "string") out[k] = v;
    else if (typeof v === "number" || typeof v === "boolean")
      out[k] = String(v);
  }
  return out;
}

/** `Date` of an OTLP nanosecond timestamp (a decimal string). */
export const nanoToDate = (nano: string): Date =>
  new Date(Number(BigInt(nano) / 1_000_000n));

/**
 * A nanosecond epoch as an RFC 3339 UTC string with microseconds (what `timestamptz` keeps; a
 * JS `Date` would cut them to milliseconds). `plusMicros` shifts it: an event is dated one
 * microsecond after the end of its span, so a retrieval that starts at the very instant a write
 * or a read ended is judged before it (ties count as "after the read").
 */
export function nanoToTimestamp(nano: string, plusMicros = 0): string {
  const micros = BigInt(nano) / 1_000n + BigInt(plusMicros);
  const seconds = new Date(Number(micros / 1_000_000n) * 1000).toISOString();
  const fraction = (micros % 1_000_000n).toString().padStart(6, "0");
  return `${seconds.slice(0, 19)}.${fraction}Z`;
}

/** `ok`, `error` or `unset` from an OTLP status code (1 OK, 2 ERROR). */
export function statusOfCode(code: number): "ok" | "error" | "unset" {
  if (code === 1) return "ok";
  return code === 2 ? "error" : "unset";
}

/** OTel span kind CLIENT. */
const SPAN_KIND_CLIENT = 3;

/**
 * A call that crosses a process boundary, so its other side is expected as a span of another
 * service: span kind CLIENT, or an MCP / RPC call (`mcp.*`, `jsonrpc.*`, `rpc.system`). An
 * INTERNAL in-process tool or retriever is not remote.
 */
export function isRemoteCall(
  spanKind: number,
  attributeKeys: Iterable<string>,
): boolean {
  if (spanKind === SPAN_KIND_CLIENT) return true;
  for (const key of attributeKeys) {
    if (
      key === "rpc.system" ||
      key.startsWith("mcp.") ||
      key.startsWith("jsonrpc.")
    )
      return true;
  }
  return false;
}
