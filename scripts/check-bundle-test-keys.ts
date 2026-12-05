// Fails when a production build still holds the test keyring of the license verifier, or the test-only paid feature and route.
// Why: test public keys are read only behind the build-time constant `__CTXFLOW_TEST_KEYRING__`
// (server/license/keyring.ts); a build without it must have dropped both that name and the env var
// it guards. Run it on the output of a normal `pnpm build` (not on the test build of tests/support/stack.ts).
// Usage: pnpm check:bundle [path/to/.output]
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const FORBIDDEN = [
  "__CTXFLOW_TEST_KEYRING__",
  "CTXFLOW_TEST_PUBLIC_KEYS",
  // The paid feature and the paid route that exist only in the test build.
  "__CTXFLOW_TEST_FEATURES__",
  "ctxflow_test_paid_feature",
  "/api/_test/paid-feature",
];

/** Every file under `dir`, recursively. */
function files(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory()
      ? files(join(dir, entry.name))
      : [join(dir, entry.name)],
  );
}

const root = resolve(
  process.argv[2] ??
    join(dirname(fileURLToPath(import.meta.url)), "../.output"),
);
let scanned = 0;
const hits: string[] = [];
for (const file of files(root)) {
  if (!/\.(m?js|cjs|json|map)$/.test(file)) continue;
  scanned++;
  const text = readFileSync(file, "utf8");
  for (const name of FORBIDDEN) {
    if (text.includes(name)) hits.push(`${file}: ${name}`);
  }
}
if (scanned === 0) {
  console.error(`check:bundle: no bundle files under ${root}; build first.`);
  process.exit(1);
}
if (hits.length > 0) {
  console.error(
    `check:bundle: the test keyring is in the build:\n  ${hits.join("\n  ")}`,
  );
  process.exit(1);
}
console.log(`check:bundle: ${scanned} files, no test keyring.`);
