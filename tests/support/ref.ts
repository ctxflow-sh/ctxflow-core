import { createHash } from "node:crypto";

/**
 * `stableRef(scope, ...parts)`: base64url (no padding) of the first 16 bytes of
 * sha256(scope || 0x00 || part1 || 0x00 || part2 ...), strings as UTF-8. The server computes the
 * same ref for traces, spans and conversations; the formula is pinned by
 * go/internal/platform/wire/contract_test.go.
 */
export function stableRef(scope: string, ...parts: readonly string[]): string {
  const hash = createHash("sha256").update(scope, "utf8");
  for (const part of parts) hash.update("\0").update(part, "utf8");
  return hash.digest().subarray(0, 16).toString("base64url");
}
