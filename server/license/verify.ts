import canonicalize from "canonicalize";
import type { z } from "zod";
import {
  CERT_SIGNING_PREFIX,
  CERT_VERSION,
  MAX_CERT_SIGNATURES,
  certEnvelopeSchema,
  certPayloadSchema,
  type CertPayload,
  type CertRejection,
  type LicenseScope,
} from "#shared/license";

/** A trusted public key: `publicKey` is the raw key, base64url. */
export interface KeyringEntry {
  alg: string;
  kid: string;
  publicKey: string;
}

/** Trusted keys, and the algorithms of which a cert needs a valid signature. */
export interface Keyring {
  requiredAlgs: readonly string[];
  keys: readonly KeyringEntry[];
}

/** What a cert is checked against. */
export interface VerifyContext {
  /** The `instance_id` of this instance: a cert bound to another one is invalid. */
  instanceId: string;
  /** The scope the cert must have: an instance cert and an org cert are never interchangeable. */
  scope: LicenseScope;
  /** For an org cert: the org it must be bound to. Without it any org passes (the caller reads `org_id`). */
  orgId?: string;
}

export type VerifyResult =
  { ok: true; payload: CertPayload } | { ok: false; reason: CertRejection };

const reject = (reason: CertRejection) => ({ ok: false as const, reason });

const BASE64URL = /^[A-Za-z0-9_-]+$/;

/** Decodes unpadded base64url; null when it is not. */
function fromBase64Url(text: string): Uint8Array<ArrayBuffer> | null {
  if (!BASE64URL.test(text) || text.length % 4 === 1) return null;
  const base64 = text.replace(/-/g, "+").replace(/_/g, "/");
  const binary = atob(base64.padEnd(Math.ceil(base64.length / 4) * 4, "="));
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

/** Signature algorithms this verifier implements: `(public key, signature, message) -> valid`. */
const VERIFIERS: Record<
  string,
  (
    publicKey: Uint8Array<ArrayBuffer>,
    sig: Uint8Array<ArrayBuffer>,
    message: Uint8Array<ArrayBuffer>,
  ) => Promise<boolean>
> = {
  Ed25519: async (publicKey, sig, message) => {
    const key = await crypto.subtle.importKey(
      "raw",
      publicKey,
      { name: "Ed25519" },
      false,
      ["verify"],
    );
    return crypto.subtle.verify({ name: "Ed25519" }, key, sig, message);
  },
};

/** True for an object whose prototype is `Object.prototype` or null (what `JSON.parse` builds). */
function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return false;
  }
  const proto: unknown = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

/** True when every value is a string, boolean, array, object or safe integer (no float, no null). */
function hasAllowedValues(value: unknown): boolean {
  if (typeof value === "string" || typeof value === "boolean") return true;
  if (typeof value === "number") return Number.isSafeInteger(value);
  if (Array.isArray(value)) return value.every(hasAllowedValues);
  if (typeof value === "object" && value !== null) {
    return Object.values(value).every(hasAllowedValues);
  }
  return false;
}

/**
 * `hasAllowedValues` for a cert payload, with one exception: a value of `limits` may be null (no
 * limit for that name). A null anywhere else is still refused.
 */
function hasAllowedPayloadValues(payload: Record<string, unknown>): boolean {
  const { limits, ...rest } = payload;
  if (!hasAllowedValues(rest)) return false;
  if (limits === undefined) return true;
  return hasAllowedValues(
    isPlainObject(limits)
      ? Object.values(limits).filter((value) => value !== null)
      : limits,
  );
}

/** One signature against the bytes: false when the key is bad, the signature is not base64url or it does not verify. */
async function signatureHolds(
  entry: KeyringEntry,
  sig: string,
  message: Uint8Array<ArrayBuffer>,
): Promise<boolean> {
  const verify = VERIFIERS[entry.alg];
  const publicKey = fromBase64Url(entry.publicKey);
  const signature = fromBase64Url(sig);
  if (verify === undefined || publicKey === null || signature === null) {
    return false;
  }
  try {
    return await verify(publicKey, signature, message);
  } catch {
    return false;
  }
}

type Rejected = ReturnType<typeof reject>;
type Signatures = z.infer<typeof certEnvelopeSchema>["signatures"];

/** Parses the raw text into the payload (from the raw parse, never from a zod copy) and the signatures. */
function parseEnvelope(
  raw: string,
): Rejected | { payload: Record<string, unknown>; signatures: Signatures } {
  let json: unknown;
  try {
    json = JSON.parse(raw);
  } catch {
    return reject("malformed");
  }
  // The signed bytes must come from exactly what the signer canonicalized. Zod reads only the signatures.
  if (!isPlainObject(json)) return reject("malformed");
  const payload: unknown = json.payload;
  if (!isPlainObject(payload)) return reject("malformed");
  const parsedSignatures = certEnvelopeSchema.shape.signatures.safeParse(
    json.signatures,
  );
  if (!parsedSignatures.success) return reject("malformed");
  if (parsedSignatures.data.length > MAX_CERT_SIGNATURES) {
    return reject("too_many_signatures");
  }
  return { payload, signatures: parsedSignatures.data };
}

/** Applies the signature policy to `signatures` over `message`; null when it holds. */
async function checkSignatures(
  signatures: Signatures,
  keyring: Keyring,
  message: Uint8Array<ArrayBuffer>,
): Promise<Rejected | null> {
  const seen = new Set<string>();
  const verifiedAlgs = new Set<string>();
  for (const { alg, kid, sig } of signatures) {
    const id = JSON.stringify([alg, kid]);
    if (seen.has(id)) return reject("duplicate_signature");
    seen.add(id);
    const entry = keyring.keys.find((k) => k.alg === alg && k.kid === kid);
    // An alg or kid this build does not know says nothing about the cert.
    if (entry === undefined) continue;
    if (!(await signatureHolds(entry, sig, message))) {
      return reject("bad_signature");
    }
    verifiedAlgs.add(alg);
  }
  if (!keyring.requiredAlgs.every((alg) => verifiedAlgs.has(alg))) {
    return reject("missing_signature");
  }
  return null;
}

/** Validates the signed payload and binds it to this instance, scope and org. */
function checkPayload(
  payload: Record<string, unknown>,
  ctx: VerifyContext,
): VerifyResult {
  if (payload.v !== CERT_VERSION) return reject("unknown_version");
  const parsed = certPayloadSchema.safeParse(payload);
  if (!parsed.success) return reject("invalid_payload");
  const data = parsed.data;
  if (data.iat > data.exp) return reject("iat_after_exp");
  if (data.instance_id !== ctx.instanceId) return reject("wrong_instance");
  if (data.scope !== ctx.scope) return reject("wrong_scope");
  if (
    data.scope === "org" &&
    ctx.orgId !== undefined &&
    data.org_id !== ctx.orgId
  ) {
    return reject("wrong_org");
  }
  return { ok: true, payload: data };
}

/**
 * Verifies a cert (raw JSON text) against a keyring. Order: parse the raw JSON, canonicalize the RAW
 * payload (RFC 8785), verify `"ctxflow-license-v1\n" || JCS(payload)`, and only then validate the
 * payload with zod (zod strips unknown fields, so it must never feed the signed bytes).
 *
 * Policy: a signature whose `(alg, kid)` is in the keyring and fails invalidates the cert; a
 * signature that is not in the keyring is ignored; every required alg needs a valid signature; at
 * most 8 signatures, no repeated `(alg, kid)`. Never throws on bad input.
 */
export async function verifyCert(
  raw: string,
  keyring: Keyring,
  ctx: VerifyContext,
): Promise<VerifyResult> {
  const envelope = parseEnvelope(raw);
  if ("ok" in envelope) return envelope;
  const { payload, signatures } = envelope;
  if (!hasAllowedPayloadValues(payload)) return reject("payload_values");
  const canonical = canonicalize(payload);
  if (canonical === undefined) return reject("malformed");
  const message = new TextEncoder().encode(CERT_SIGNING_PREFIX + canonical);
  const rejected = await checkSignatures(signatures, keyring, message);
  if (rejected !== null) return rejected;
  return checkPayload(payload, ctx);
}
