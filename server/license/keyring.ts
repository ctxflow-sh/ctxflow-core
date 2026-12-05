import { z } from "zod";
import type { Keyring, KeyringEntry } from "./verify";

/**
 * Build-time switch (see `nitro.replace` in `nuxt.config.ts`). It is `true` only in the build the
 * integration and e2e tests run against; in a production build it is `false` and the branch that
 * reads test keys is removed from the bundle (`pnpm check:bundle` fails the build if it is not).
 */
declare const __CTXFLOW_TEST_KEYRING__: boolean;

/**
 * Production keys: the active one and an offline standby. Removing a key needs a new image.
 * TODO: fill both slots with the public keys of the signing service key ceremony. A slot with a
 * `null` key is a placeholder: it is left out of the keyring, so until both are filled no cert
 * verifies (a made-up key could be a weak one, so no dummy key is used).
 */
const PRODUCTION_SLOTS: readonly {
  alg: string;
  kid: string;
  publicKey: string | null;
}[] = [
  { alg: "Ed25519", kid: "active", publicKey: null },
  { alg: "Ed25519", kid: "standby", publicKey: null },
];

/** First 16 hex of the SHA-256 of the raw public key (base64url). */
async function kidOf(publicKey: string): Promise<string> {
  const raw = Uint8Array.from(
    atob(publicKey.replace(/-/g, "+").replace(/_/g, "/")),
    (c) => c.charCodeAt(0),
  );
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", raw));
  return Array.from(digest.slice(0, 8), (b) =>
    b.toString(16).padStart(2, "0"),
  ).join("");
}

/** Builds a keyring, throwing when an entry's `kid` is not the hash of its key: a wrong entry must fail loudly. */
async function buildKeyring(
  slots: readonly { alg: string; kid: string; publicKey: string | null }[],
): Promise<Keyring> {
  const keys: KeyringEntry[] = [];
  for (const { alg, kid, publicKey } of slots) {
    if (publicKey === null) continue;
    const expected = await kidOf(publicKey);
    if (kid !== expected) {
      throw new Error(`license keyring: kid ${kid} is not ${expected}`);
    }
    keys.push({ alg, kid, publicKey });
  }
  return { requiredAlgs: ["Ed25519"], keys };
}

const testKeysSchema = z.array(
  z.object({ alg: z.string(), kid: z.string(), publicKey: z.string() }),
);

/** Keys of a test run: a JSON array of `KeyringEntry` in `CTXFLOW_TEST_PUBLIC_KEYS`. */
function testKeyring(): Promise<Keyring> | null {
  const raw = process.env.CTXFLOW_TEST_PUBLIC_KEYS;
  if (raw === undefined || raw === "") return null;
  return buildKeyring(testKeysSchema.parse(JSON.parse(raw)));
}

let cached: Promise<Keyring> | undefined;

/** The keyring the running build trusts (built and checked once per process or isolate). */
export function activeKeyring(): Promise<Keyring> {
  cached ??= (() => {
    if (__CTXFLOW_TEST_KEYRING__) {
      const test = testKeyring();
      if (test !== null) return test;
    }
    return buildKeyring(PRODUCTION_SLOTS);
  })();
  return cached;
}
