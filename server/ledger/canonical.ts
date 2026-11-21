import { createHash } from "node:crypto";
import { z } from "zod";

/** A JSON value: what a ledger payload may hold. */
export type JsonValue =
  string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue };

/** Zod schema of {@link JsonValue}, to read `jsonb` back without a cast. */
export const jsonValueSchema: z.ZodType<JsonValue> = z.lazy(() =>
  z.union([
    z.string(),
    z.number(),
    z.boolean(),
    z.null(),
    z.array(jsonValueSchema),
    z.record(z.string(), jsonValueSchema),
  ]),
);

/**
 * Canonical JSON of a value. Compatible with RFC 8785 (JCS) for the values we store: object keys
 * sorted by UTF-16 code units, no whitespace, strings and numbers as `JSON.stringify` writes
 * them (shortest round-trip number form). Throws on a non-finite number. Payloads hold no
 * integer above 2^53 as a number (OTLP int64 values are decimal strings), so a `jsonb` round
 * trip returns the same text.
 */
export function canonicalJson(value: JsonValue): string {
  if (value === null || typeof value === "boolean")
    return JSON.stringify(value);
  if (typeof value === "number") {
    if (!Number.isFinite(value))
      throw new Error("canonicalJson: non-finite number");
    return JSON.stringify(value);
  }
  if (typeof value === "string") return JSON.stringify(value);
  if (Array.isArray(value)) return `[${value.map(canonicalJson).join(",")}]`;
  const entries = Object.keys(value)
    .sort()
    .map((key) => {
      const member = value[key];
      if (member === undefined)
        throw new Error("canonicalJson: undefined member");
      return `${JSON.stringify(key)}:${canonicalJson(member)}`;
    });
  return `{${entries.join(",")}}`;
}

/** Lowercase hex SHA-256 of the UTF-8 bytes of the given texts, in order. */
export function sha256Hex(...parts: readonly string[]): string {
  const hash = createHash("sha256");
  for (const part of parts) hash.update(part, "utf8");
  return hash.digest("hex");
}

/** What the hash of an event binds besides the payload: who, where, what, when. */
export interface EnvelopeMeta {
  tenantId: string;
  projectId: string;
  environmentId: string;
  seq: number;
  kind: string;
  /** ISO 8601 UTC with milliseconds (`Date.toISOString()`), set by the app. */
  receivedAt: string;
}

/** Version of the hashed envelope; bump it if the envelope fields ever change. */
export const ENVELOPE_VERSION = 1;

/**
 * Canonical JSON of the envelope `{v, tenant, project, environment, seq, kind, receivedAt,
 * payload}`, built from the already canonical payload text so a big payload is serialized once.
 * Keys are written in canonical (sorted) order; equal to `canonicalJson` of the whole object.
 */
export function envelopeCanonical(
  meta: EnvelopeMeta,
  payloadCanonical: string,
): string {
  const j = JSON.stringify;
  return (
    `{"environment":${j(meta.environmentId)},"kind":${j(meta.kind)},` +
    `"payload":${payloadCanonical},"project":${j(meta.projectId)},` +
    `"receivedAt":${j(meta.receivedAt)},"seq":${j(meta.seq)},` +
    `"tenant":${j(meta.tenantId)},"v":${j(ENVELOPE_VERSION)}}`
  );
}

/**
 * Hash of a ledger event: lowercase hex SHA-256 of `prev_hash || canonical_json(envelope)`
 * (UTF-8), where `prev_hash` is the 64 hex characters of the previous event and the empty
 * string for the first event of a chain.
 */
export function chainHash(
  prevHash: string | null,
  envelopeCanonicalText: string,
): string {
  return sha256Hex(prevHash ?? "", envelopeCanonicalText);
}
