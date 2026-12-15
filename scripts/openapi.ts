// Writes the OpenAPI documents of the API contract: `openapi.internal.json` (every procedure) and
// `openapi.public.json` (only `meta.status === "done"` and `meta.audience === "public"`). Run by `pnpm build` after Nitro, which
// empties the output directory first. The app serves the public one at runtime (`GET /api/v1/openapi.json`) with the same generator.
// Usage: node scripts/openapi.ts [outDir]   (default: .output/openapi)
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { loadContract, REPO_ROOT } from "./lib/load-contract.ts";
import { loadOpenApiGenerator } from "./lib/openapi.ts";

const outDir = resolve(REPO_ROOT, process.argv[2] ?? ".output/openapi");
mkdirSync(outDir, { recursive: true });
const contract = await loadContract();
const generateOpenApi = await loadOpenApiGenerator();
const pkg: unknown = JSON.parse(
  readFileSync(resolve(REPO_ROOT, "package.json"), "utf8"),
);
const version =
  typeof pkg === "object" &&
  pkg !== null &&
  "version" in pkg &&
  typeof pkg.version === "string"
    ? pkg.version
    : "0.0.0";
for (const audience of ["internal", "public"] as const) {
  const document = await generateOpenApi(contract, audience, version);
  const file = resolve(outDir, `openapi.${audience}.json`);
  writeFileSync(file, `${JSON.stringify(document, null, 2)}\n`);
  console.log(
    `openapi: ${file} (${Object.keys(document.paths ?? {}).length} paths)`,
  );
}
