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
 * TODO: replace both placeholders with the public keys of the key ceremony (private repo
 * ctxflow-sh/ctxflow-license). Until then no cert verifies.
 */
const PRODUCTION_KEYS: readonly KeyringEntry[] = [
  {
    alg: "Ed25519",
    kid: "0000000000000000",
    publicKey: "PLACEHOLDER-ACTIVE-KEY-NOT-A-REAL-KEY",
  },
  {
    alg: "Ed25519",
    kid: "1111111111111111",
    publicKey: "PLACEHOLDER-STANDBY-KEY-NOT-A-REAL-KEY",
  },
];

const PRODUCTION_KEYRING: Keyring = {
  requiredAlgs: ["Ed25519"],
  keys: PRODUCTION_KEYS,
};

const testKeysSchema = z.array(
  z.object({ alg: z.string(), kid: z.string(), publicKey: z.string() }),
);

/** Keys of a test run: a JSON array of `KeyringEntry` in `CTXFLOW_TEST_PUBLIC_KEYS`. */
function testKeyring(): Keyring | null {
  const raw = process.env.CTXFLOW_TEST_PUBLIC_KEYS;
  if (raw === undefined || raw === "") return null;
  return {
    requiredAlgs: ["Ed25519"],
    keys: testKeysSchema.parse(JSON.parse(raw)),
  };
}

/** The keyring the running build trusts. */
export function activeKeyring(): Keyring {
  if (__CTXFLOW_TEST_KEYRING__) {
    const test = testKeyring();
    if (test !== null) return test;
  }
  return PRODUCTION_KEYRING;
}
