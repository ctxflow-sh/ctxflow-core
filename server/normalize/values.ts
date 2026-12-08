/**
 * Value helpers shared by the adapters: untrusted attribute values are checked here, so every
 * dialect applies the same bounds.
 */

import { STEP_ATTEMPT } from "../semconv/generated";
import type { Attributes } from "./types";

/** Documents read per span; a document index at or above this is ignored. */
const MAX_DOC_INDEX = 10_000;

const DOC_INDEX = /^(0|[1-9]\d{0,8})$/;

/**
 * Prefix of the derived attributes the ingest adds to a span: `{prefix}{content key}` holds the
 * plain sha256 (64 lowercase hex) of the text of that content attribute, made before the text is
 * taken off the span (ADR-016). Not a `ctxflow.*` key: those belong to the registry.
 */
export const DERIVED_HASH_PREFIX = "ctxflow_core.hash.";

/** Hex sha256 of a text (the derived hashes, and `ctxflow.retrieval.item_hashes`). */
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

/** What a span says about model usage: counts as reported (cache and reasoning ones are sub-counts) and the provider. */
export interface UsageFields {
  tokensIn?: number;
  tokensOut?: number;
  tokensCacheRead?: number;
  tokensCacheWrite?: number;
  tokensReasoning?: number;
  provider?: string;
}

/** The usage fields that have a value. The argument is a typed literal, so a wrong field name fails the type check. */
export function definedUsage(u: {
  [K in keyof UsageFields]: UsageFields[K] | undefined;
}): UsageFields {
  return {
    ...(u.tokensIn === undefined ? {} : { tokensIn: u.tokensIn }),
    ...(u.tokensOut === undefined ? {} : { tokensOut: u.tokensOut }),
    ...(u.tokensCacheRead === undefined
      ? {}
      : { tokensCacheRead: u.tokensCacheRead }),
    ...(u.tokensCacheWrite === undefined
      ? {}
      : { tokensCacheWrite: u.tokensCacheWrite }),
    ...(u.tokensReasoning === undefined
      ? {}
      : { tokensReasoning: u.tokensReasoning }),
    ...(u.provider === undefined ? {} : { provider: u.provider }),
  };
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

/** A nanosecond epoch as RFC 3339 UTC with microseconds, shifted by `plusMicros` (see the README). */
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

/**
 * Key of the derived attribute that marks which content attribute the ingest took URL parts from
 * (`url.full` or `http.url`): the parts it added (`url.scheme`, `server.address`, `server.port`,
 * `url.path`) are the core's, not the producer's (ADR-016). Not a `ctxflow.*` key.
 */
export const DERIVED_URL_SOURCE_KEY = "ctxflow_core.derived.url_source";

/** Name of an MCP server that tells nothing about itself (D19). */
export const UNKNOWN_MCP_SERVER = "Unknown server";

/**
 * Server of an MCP call by side (6-2, D19): a server span names itself by its `service.name`, a
 * client span by the address it called (`host[:port]`). Undefined for a client span with no
 * address: the paired server span, if any, decides.
 */
export function mcpServerName(
  side: "client" | "server",
  service: string | undefined,
  address: string | undefined,
  port: number | undefined,
): string | undefined {
  if (side === "server") {
    return service === undefined || service.startsWith("unknown_service")
      ? UNKNOWN_MCP_SERVER
      : service;
  }
  if (address === undefined) return undefined;
  return port === undefined ? address : `${address}:${port}`;
}

/**
 * The best server name of several candidates of one call: the first real one, else "Unknown
 * server" when any candidate says so, else undefined (the call is not an MCP call).
 */
export function pickServerName(
  candidates: readonly (string | undefined)[],
): string | undefined {
  const named = candidates.find(
    (c) => c !== undefined && c !== UNKNOWN_MCP_SERVER,
  );
  if (named !== undefined) return named;
  return candidates.includes(UNKNOWN_MCP_SERVER)
    ? UNKNOWN_MCP_SERVER
    : undefined;
}

const ENCODER = new TextEncoder();
const ELLIPSIS = "\u2026";

/**
 * `text` cut to at most `maxBytes` UTF-8 bytes at a code point boundary (a surrogate pair is never
 * split), with a trailing `…` when it was cut. Text that fits is returned as is.
 */
export function clipUtf8(text: string, maxBytes: number): string {
  if (ENCODER.encode(text).length <= maxBytes) return text;
  const budget = maxBytes - ENCODER.encode(ELLIPSIS).length;
  let used = 0;
  let out = "";
  for (const ch of text) {
    const size = ENCODER.encode(ch).length;
    if (used + size > budget) break;
    used += size;
    out += ch;
  }
  return out + ELLIPSIS;
}

/** Longest display name (step, pipeline) stored, in UTF-8 bytes: far below the btree row limit. */
const MAX_NAME_BYTES = 512;

/** A step or pipeline name cut to `MAX_NAME_BYTES`, so an index that holds it never fails on a long value. */
export const boundName = (name: string): string =>
  clipUtf8(name, MAX_NAME_BYTES);

/** Largest `step.attempt` the integer column stores. */
const MAX_ATTEMPT = 2_147_483_647;

/**
 * `ctxflow.step.attempt` when it is a whole number from 1 that fits the column. A whole number
 * above the column range is not stored and its key is reported in `ignored`.
 */
export function attemptOf(a: Attributes): {
  attempt?: number;
  ignored: string[];
} {
  const n = a.number(STEP_ATTEMPT);
  if (n === undefined || !Number.isSafeInteger(n) || n < 1)
    return { ignored: [] };
  return n > MAX_ATTEMPT
    ? { ignored: [STEP_ATTEMPT] }
    : { attempt: n, ignored: [] };
}
