// Fails when a production slot of the license keyring still has no public key.
// Why: a slot with a `null` key is left out of the keyring (server/license/keyring.ts), so a build
// whose slots are all empty verifies no cert at all. A release must ship the real keys of the
// signing service. This belongs to the release checklist: run it before tagging a release. It is
// not part of `pnpm check` or CI while the keys are not in place.
// The slots are read from the source text, so the script needs no build and no TypeScript path aliases.
// Usage: pnpm check:keyring
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const source = readFileSync(
  join(dirname(fileURLToPath(import.meta.url)), "../server/license/keyring.ts"),
  "utf8",
);
const body = /PRODUCTION_SLOTS[^=]*=\s*\[([\s\S]*?)\n\];/.exec(source)?.[1];
if (body === undefined) {
  console.error(
    "check:keyring: PRODUCTION_SLOTS not found in server/license/keyring.ts.",
  );
  process.exit(1);
}
const slots = [
  ...body.matchAll(/kid:\s*"([^"]+)"[^}]*?publicKey:\s*([^,}]+)/g),
];
if (slots.length === 0) {
  console.error("check:keyring: no production slot found.");
  process.exit(1);
}
const empty = slots
  .filter(([, , key]) => key?.trim() === "null")
  .map(([, kid]) => kid);
if (empty.length > 0) {
  console.error(
    `check:keyring: production slot(s) without a public key: ${empty.join(", ")}. No cert verifies in a production build until they hold the signing service keys.`,
  );
  process.exit(1);
}
console.log(`check:keyring: ${slots.length} production slots have a key.`);
