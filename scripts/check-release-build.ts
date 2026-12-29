// Release build gate. Fails when a file that builds the release (the image, the release workflow, the release
// archives, the release target of go/Makefile) names the `testbuild` tag. That tag adds test-only routes and lets the
// license keyring read keys from the environment, so a release built with it would accept forged licenses.
// Usage: pnpm check:release-build
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const RELEASE_FILES = [
  "Dockerfile",
  ".github/workflows/release.yml",
  "scripts/release-dist.sh",
];

/** The text that builds the release in go/Makefile: its `release` recipe and every GOFLAGS line (`-tags` reaches every build). */
function makefileReleaseText(): string {
  const lines = readFileSync(resolve(REPO_ROOT, "go/Makefile"), "utf8").split(
    "\n",
  );
  const out: string[] = [];
  let inRelease = false;
  for (const line of lines) {
    if (/^release:/.test(line)) inRelease = true;
    else if (inRelease && !/^[\t ]/.test(line)) inRelease = false;
    if (inRelease || /GOFLAGS/.test(line)) out.push(line);
  }
  return out.join("\n");
}

const offenders = RELEASE_FILES.filter((file) =>
  /testbuild/.test(readFileSync(resolve(REPO_ROOT, file), "utf8")),
);
if (/testbuild/.test(makefileReleaseText())) offenders.push("go/Makefile");

if (offenders.length > 0) {
  for (const file of offenders) {
    console.error(`${file}: the release build must not use the testbuild tag`);
  }
  process.exit(1);
}
