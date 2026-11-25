import {
  createHash,
  createPrivateKey,
  createPublicKey,
  sign,
  type KeyObject,
} from "node:crypto";
import { ADAPTER_SIGNATURE_ALGORITHM } from "#shared/adapters";
import { log } from "../log";
import { runtimeEnv } from "../utils/cloudflare-env";

/** Environment variable that holds the private signing key of the deployment. */
const SIGNING_KEY_ENV = "CTXFLOW_ADAPTER_SIGNING_KEY";

/** PKCS#8 DER prefix of an Ed25519 private key; the 32-byte seed follows. */
const ED25519_PKCS8_PREFIX = Buffer.from(
  "302e020100300506032b657004220420",
  "hex",
);

/** The key is not set or not a valid Ed25519 key: a deployment error, not a client error. */
export class SigningKeyError extends Error {}

/** A signing key and its id. */
export interface SigningKey {
  privateKey: KeyObject;
  /** First 16 hex of sha256 of the raw 32-byte public key (see {@link keyIdOf}). */
  keyId: string;
}

/** Key id of an Ed25519 public key: first 16 hex chars of sha256 of its raw 32 bytes. */
function keyIdOf(publicKey: KeyObject): string {
  const x = publicKey.export({ format: "jwk" }).x;
  if (x === undefined) throw new SigningKeyError("not an Ed25519 public key");
  return createHash("sha256")
    .update(Buffer.from(x, "base64url"))
    .digest("hex")
    .slice(0, 16);
}

/**
 * Parses an Ed25519 private key given as a PKCS#8 PEM or as the base64 of the raw 32-byte seed.
 * Throws {@link SigningKeyError} on anything else.
 */
function parseSigningKey(value: string): SigningKey {
  const text = value.trim();
  let privateKey: KeyObject;
  try {
    if (text.startsWith("-----BEGIN")) {
      privateKey = createPrivateKey(text.replace(/\\n/g, "\n"));
    } else {
      const seed = Buffer.from(text, "base64");
      if (seed.length !== 32) throw new Error("raw key must be 32 bytes");
      privateKey = createPrivateKey({
        key: Buffer.concat([ED25519_PKCS8_PREFIX, seed]),
        format: "der",
        type: "pkcs8",
      });
    }
  } catch (error) {
    throw new SigningKeyError(
      `${SIGNING_KEY_ENV} is not a valid Ed25519 private key (PKCS#8 PEM or base64 of 32 raw bytes): ${error instanceof Error ? error.message : String(error)}`,
    );
  }
  if (privateKey.asymmetricKeyType !== "ed25519") {
    throw new SigningKeyError(`${SIGNING_KEY_ENV} is not an Ed25519 key`);
  }
  return { privateKey, keyId: keyIdOf(createPublicKey(privateKey)) };
}

/** The deployment signing key from the environment; throws {@link SigningKeyError} when unset. */
export function loadSigningKey(
  env: NodeJS.ProcessEnv = runtimeEnv(),
): SigningKey {
  const value = env[SIGNING_KEY_ENV];
  if (value === undefined || value.trim() === "") {
    throw new SigningKeyError(
      `${SIGNING_KEY_ENV} is not set: adapters cannot be published without the deployment signing key`,
    );
  }
  return parseSigningKey(value);
}

/** Base64 Ed25519 signature over exactly `bytes`. */
export function signBytes(key: SigningKey, bytes: Uint8Array): string {
  return sign(null, bytes, key.privateKey).toString("base64");
}

/** The public half of the deployment signing key. */
export interface PublicSigningKey {
  algorithm: typeof ADAPTER_SIGNATURE_ALGORITHM;
  keyId: string;
  publicKeyPem: string;
}

/**
 * The public key and id of the deployment signing key, derived by the same loader publish uses
 * (so `keyId` equals the one in published versions); null when the key is unset or malformed.
 * The private key never leaves this module.
 */
export function loadPublicSigningKey(
  env: NodeJS.ProcessEnv = runtimeEnv(),
): PublicSigningKey | null {
  try {
    const key = loadSigningKey(env);
    return {
      algorithm: ADAPTER_SIGNATURE_ALGORITHM,
      keyId: key.keyId,
      publicKeyPem: createPublicKey(key.privateKey)
        .export({ format: "pem", type: "spki" })
        .toString(),
    };
  } catch (error) {
    if (error instanceof SigningKeyError) {
      // Unset is the normal "no key" state; a set but unreadable key is a deployment error.
      if ((env[SIGNING_KEY_ENV] ?? "").trim() !== "") {
        log.error(`adapters: ${error.message}`);
      }
      return null;
    }
    throw error;
  }
}
