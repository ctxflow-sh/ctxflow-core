// Release build gate. Fails when a file that builds the release (the image, the release workflow, the release
// archives) names the `testbuild` tag. That tag adds test-only routes and lets the license keyring read keys from the
// environment, so a release built with it would accept forged licenses.
// Usage: pnpm check:release-build
import { readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const RELEASE_FILES = [
  "Dockerfile",
  ".github/workflows/release.yml",
  "scripts/release-dist.sh",
];

const offenders = RELEASE_FILES.filter((file) =>
  /testbuild/.test(readFileSync(resolve(REPO_ROOT, file), "utf8")),
);

if (offenders.length > 0) {
  for (const file of offenders) {
    console.error(
      `${relative(REPO_ROOT, resolve(REPO_ROOT, file))}: the release build must not use the testbuild tag`,
    );
  }
  process.exit(1);
}
