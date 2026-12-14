// Fails when a production slot of the license keyring still has no public key.
// Why: a slot with a `null` key is left out of the keyring (server/license/keyring-slots.ts), so a
// build whose slots are all empty verifies no cert at all. A release must ship the real keys of the
// signing service. This belongs to the release checklist: run it before tagging a release. It is
// not part of `pnpm check` or CI while the keys are not in place.
// Usage: pnpm check:keyring
import { PRODUCTION_SLOTS } from "../server/license/keyring-slots.ts";

const empty = PRODUCTION_SLOTS.filter(
  ({ publicKey }) => publicKey === null || publicKey.trim() === "",
).map(({ kid }) => kid);
if (PRODUCTION_SLOTS.length === 0 || empty.length > 0) {
  console.error(
    `check:keyring: production slot(s) without a public key: ${empty.join(", ") || "(no slots)"}. No cert verifies in a production build until they hold the signing service keys.`,
  );
  process.exit(1);
}
console.log(
  `check:keyring: ${PRODUCTION_SLOTS.length} production slots have a key.`,
);
