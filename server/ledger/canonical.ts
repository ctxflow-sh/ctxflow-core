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
 * Canonical JSON of a value, the input of the ledger hash. Compatible with RFC 8785 (JCS) for
 * the values we store: object keys sorted by UTF-16 code units, no whitespace, strings and
 * numbers as `JSON.stringify` writes them (shortest round-trip number form). Throws on a
 * non-finite number. Payloads hold no integer above 2^53 as a number (OTLP int64 values are
 * strings), so a `jsonb` round trip returns the same text.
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

/**
 * Hash of a ledger event: lowercase hex SHA-256 of the UTF-8 bytes of
 * `prev_hash || canonical_json(payload)`, where `prev_hash` is the 64 hex characters of the
 * previous event and the empty string for the first event of a chain.
 */
export function chainHash(prevHash: string | null, payload: JsonValue): string {
  return createHash("sha256")
    .update(prevHash ?? "", "utf8")
    .update(canonicalJson(payload), "utf8")
    .digest("hex");
}
