/** Bytes of the digest the server keeps for a ref (`server/utils/ref.ts`). */
const REF_BYTES = 16;

/**
 * The hashed ref of a raw OTel trace id, the id in trace URLs: the same formula as `stableRef` in
 * `server/utils/ref.ts` (`base64url(sha256(scope 0x00 part))[0:16 bytes]`) with the environment id
 * as scope. The formula is a contract of the server; keep both in step (`stableRef` carries the same note).
 */
export async function traceRefOf(
  environmentId: string,
  traceId: string,
): Promise<string> {
  const bytes = new TextEncoder().encode(`${environmentId}\0${traceId}`);
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  let binary = "";
  for (const byte of digest.subarray(0, REF_BYTES))
    binary += String.fromCharCode(byte);
  // base64 without the padding: the digest slice is 16 bytes, so it always ends in "==".
  return btoa(binary).slice(0, 22).replaceAll("+", "-").replaceAll("/", "_");
}
