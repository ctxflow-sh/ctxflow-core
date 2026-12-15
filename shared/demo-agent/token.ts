/**
 * Embed token: a compact HS256 JWS that the core signs and the demo agent service verifies.
 * WebCrypto only, so it runs on Node and on Cloudflare Workers. Part of the demo agent protocol;
 * the service vendors this folder (see `protocol.ts`).
 */
import { z } from "zod";

/** Longest lifetime (`exp - iat`) of an embed token, in seconds. */
export const EMBED_TOKEN_MAX_SECONDS = 900;

/** Clock skew tolerated between the signer and the verifier, in seconds. */
const CLOCK_SKEW_SECONDS = 60;

/** Shortest accepted secret, in bytes. */
const MIN_SECRET_BYTES = 32;

/** Claims of an embed token. */
export const embedClaimsSchema = z.object({
  v: z.literal(1),
  iss: z.literal("ctxflow-core"),
  /** Origin of the service the token is for. */
  aud: z.url(),
  /** User id. */
  sub: z.string().min(1),
  /** Tenant id (a Better Auth organization id, not a UUID), project id and environment id. */
  tid: z.string().min(1).max(128),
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
  | "weak_secret"
  | "issued_in_future"
  | "invalid_lifetime"
  | "wrong_audience"
  | "expired"
  | "lifetime_too_long";

/** Thrown by `signEmbedToken` and `verifyEmbedToken`; `reason` is a stable code. */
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
const TOKEN_RE = /^([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$/;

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
    // Reject non-canonical encodings (for example non-zero trailing bits).
    return toBase64Url(bytes) === text ? bytes : null;
  } catch {
    return null;
  }
}

async function hmacKey(
  secret: string,
  usage: "sign" | "verify",
): Promise<CryptoKey> {
  if (encoder.encode(secret).length < MIN_SECRET_BYTES)
    throw new EmbedTokenError("weak_secret");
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

/**
 * Checks the time claims: `iat` not in the future (beyond the skew), `exp > iat`, a lifetime of at
 * most `EMBED_TOKEN_MAX_SECONDS`, and `exp` not further than lifetime plus skew from `now`.
 */
function assertTimeClaims(claims: EmbedClaims, now: number): void {
  if (claims.iat > now + CLOCK_SKEW_SECONDS)
    throw new EmbedTokenError("issued_in_future");
  if (claims.exp <= claims.iat) throw new EmbedTokenError("invalid_lifetime");
  if (
    claims.exp - claims.iat > EMBED_TOKEN_MAX_SECONDS ||
    claims.exp - now > EMBED_TOKEN_MAX_SECONDS + CLOCK_SKEW_SECONDS
  )
    throw new EmbedTokenError("lifetime_too_long");
}

/**
 * Validates `claims` and signs them with `secret` (at least 32 bytes); returns the compact token.
 * Throws `EmbedTokenError` when the claims or the secret are not valid. `now` (seconds) defaults
 * to the current time.
 */
export async function signEmbedToken(
  claims: EmbedClaims,
  secret: string,
  options: { now?: number } = {},
): Promise<string> {
  const parsedClaims = embedClaimsSchema.safeParse(claims);
  if (!parsedClaims.success) throw new EmbedTokenError("bad_claims");
  assertTimeClaims(
    parsedClaims.data,
    options.now ?? Math.floor(Date.now() / 1000),
  );
  const head = toBase64Url(encoder.encode(JSON.stringify(HEADER)));
  const body = toBase64Url(encoder.encode(JSON.stringify(parsedClaims.data)));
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
 * claims, secret (at least 32 bytes), audience, expiry (`exp > now`, `now` in seconds), `iat` or
 * lifetime is not valid (see `assertTimeClaims`).
 */
export async function verifyEmbedToken(
  token: string,
  secret: string,
  options: { audience: string; now: number },
): Promise<EmbedClaims> {
  const match = TOKEN_RE.exec(token);
  const [, head, body, sig] = match ?? [];
  if (head === undefined || body === undefined || sig === undefined)
    throw new EmbedTokenError("malformed");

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
  assertTimeClaims(claims, options.now);
  return claims;
}
