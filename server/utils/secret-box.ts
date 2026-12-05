const PREFIX = "enc1.";
const INFO = new TextEncoder().encode("ctxflow-secret-box-v1");

const b64 = (bytes: Uint8Array): string =>
  Buffer.from(bytes).toString("base64url");

/** AES-256-GCM key derived from `secret` with HKDF-SHA-256 (fixed info string). */
async function deriveKey(secret: string): Promise<CryptoKey> {
  const base = await crypto.subtle.importKey(
    "raw",
    new TextEncoder().encode(secret),
    "HKDF",
    false,
    ["deriveKey"],
  );
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(), info: INFO },
    base,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

/** Encrypts `value` with a key derived from `secret`; the result is `enc1.<iv>.<ciphertext>` (base64url). */
export async function encrypt(value: string, secret: string): Promise<string> {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const data = await crypto.subtle.encrypt(
    { name: "AES-GCM", iv },
    await deriveKey(secret),
    new TextEncoder().encode(value),
  );
  return `${PREFIX}${b64(iv)}.${b64(new Uint8Array(data))}`;
}

/** Decrypts the output of `encrypt`; null when it is not one or the secret is not the one used. */
export async function decrypt(
  value: string,
  secret: string,
): Promise<string | null> {
  if (!value.startsWith(PREFIX)) return null;
  const [iv, data] = value.slice(PREFIX.length).split(".");
  if (iv === undefined || data === undefined) return null;
  try {
    const plain = await crypto.subtle.decrypt(
      { name: "AES-GCM", iv: Buffer.from(iv, "base64url") },
      await deriveKey(secret),
      Buffer.from(data, "base64url"),
    );
    return new TextDecoder().decode(plain);
  } catch {
    return null;
  }
}
