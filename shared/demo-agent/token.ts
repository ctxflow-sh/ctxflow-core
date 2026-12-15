/**
 * Embed token: a compact HS256 JWS that the core signs and the demo agent service verifies.
 * WebCrypto only, so it runs on Node and on Cloudflare Workers. Part of the demo agent protocol;
 * the service vendors this folder (see `protocol.ts`).
 */
import { z } from "zod";

/** Longest lifetime (`exp - iat`) of an embed token, in seconds. */
export const EMBED_TOKEN_MAX_SECONDS = 900;

/** Claims of an embed token. */
export const embedClaimsSchema = z.object({
  v: z.literal(1),
  iss: z.literal("ctxflow-core"),
  /** Origin of the service the token is for. */
  aud: z.url(),
  /** User id. */
  sub: z.string().min(1),
  /** Tenant, project and environment ids. */
  tid: z.uuid(),
  pid: z.uuid(),
  eid: z.uuid(),
  /** Issued-at and expiry, in seconds since the epoch. */
  iat: z.number().int(),
  exp: z.number().int(),
  jti: z.string().min(1),
});

export type EmbedClaims = z.infer<typeof embedClaimsSchema>;

/** Why a token was refused. */
export type EmbedTokenErrorReason =
  | "malformed"
  | "bad_header"
  | "bad_signature"
  | "bad_claims"
  | "wrong_audience"
  | "expired"
  | "lifetime_too_long";

/** Thrown by `verifyEmbedToken`; `reason` is a stable code. */
export class EmbedTokenError extends Error {
  readonly reason: EmbedTokenErrorReason;

  constructor(reason: EmbedTokenErrorReason) {
    super(`Invalid embed token: ${reason}`);
    this.name = "EmbedTokenError";
    this.reason = reason;
  }
}

const HEADER = { alg: "HS256", typ: "JWT" } as const;
const headerSchema = z.object({
  alg: z.literal("HS256"),
  typ: z.literal("JWT"),
});
const encoder = new TextEncoder();

function toBase64Url(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary)
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replaceAll("=", "");
}

/** Decodes base64url; returns null when the input is not valid base64url. */
function fromBase64Url(text: string): Uint8Array<ArrayBuffer> | null {
  if (!/^[A-Za-z0-9_-]*$/.test(text)) return null;
  const padded = text
    .replace(/-/g, "+")
    .replace(/_/g, "/")
    .padEnd(Math.ceil(text.length / 4) * 4, "=");
  try {
    const binary = atob(padded);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
    return bytes;
  } catch {
    return null;
  }
}

function hmacKey(secret: string, usage: "sign" | "verify"): Promise<CryptoKey> {
  return crypto.subtle.importKey(
    "raw",
    encoder.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    [usage],
  );
}

/** Parses base64url JSON; returns undefined when it is not valid. */
function parseJsonPart(part: string): unknown {
  const bytes = fromBase64Url(part);
  if (!bytes) return undefined;
  try {
    return JSON.parse(new TextDecoder().decode(bytes));
  } catch {
    return undefined;
  }
}

/** Signs `claims` with `secret` and returns the compact token. */
export async function signEmbedToken(
  claims: EmbedClaims,
  secret: string,
): Promise<string> {
  const head = toBase64Url(encoder.encode(JSON.stringify(HEADER)));
  const body = toBase64Url(encoder.encode(JSON.stringify(claims)));
  const signingInput = `${head}.${body}`;
  const key = await hmacKey(secret, "sign");
  const signature = await crypto.subtle.sign(
    "HMAC",
    key,
    encoder.encode(signingInput),
  );
  return `${signingInput}.${toBase64Url(new Uint8Array(signature))}`;
}

/**
 * Verifies `token` and returns its claims. Throws `EmbedTokenError` when the signature, header,
 * claims, audience, expiry (`exp > now`, `now` in seconds) or lifetime (`exp - iat`) is not valid.
 */
export async function verifyEmbedToken(
  token: string,
  secret: string,
  options: { audience: string; now: number },
): Promise<EmbedClaims> {
  const parts = token.split(".");
  if (parts.length !== 3) throw new EmbedTokenError("malformed");
  const [head, body, sig] = parts as [string, string, string];

  if (!headerSchema.safeParse(parseJsonPart(head)).success)
    throw new EmbedTokenError("bad_header");

  const signature = fromBase64Url(sig);
  if (!signature) throw new EmbedTokenError("malformed");
  const key = await hmacKey(secret, "verify");
  const valid = await crypto.subtle.verify(
    "HMAC",
    key,
    signature,
    encoder.encode(`${head}.${body}`),
  );
  if (!valid) throw new EmbedTokenError("bad_signature");

  const parsed = embedClaimsSchema.safeParse(parseJsonPart(body));
  if (!parsed.success) throw new EmbedTokenError("bad_claims");
  const claims = parsed.data;

  if (claims.aud !== options.audience)
    throw new EmbedTokenError("wrong_audience");
  if (claims.exp <= options.now) throw new EmbedTokenError("expired");
  if (claims.exp - claims.iat > EMBED_TOKEN_MAX_SECONDS)
    throw new EmbedTokenError("lifetime_too_long");
  return claims;
}
