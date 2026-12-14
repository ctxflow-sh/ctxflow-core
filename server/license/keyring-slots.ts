/**
 * Production keys: the active one and an offline standby. Removing a key needs a new image.
 * Both slots ship without a public key. A slot with a `null` key is left out of the keyring, so
 * no cert verifies against the production keyring until the slots hold the signing service's
 * public keys (a made-up key could be a weak one, so no dummy key is used).
 */
export const PRODUCTION_SLOTS: readonly {
  alg: string;
  kid: string;
  publicKey: string | null;
}[] = [
  { alg: "Ed25519", kid: "active", publicKey: null },
  { alg: "Ed25519", kid: "standby", publicKey: null },
];
