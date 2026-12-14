// Writes the OpenAPI documents of the API contract: `openapi.internal.json` (every procedure) and
// `openapi.public.json` (only `meta.status === "done"` and `meta.audience === "public"`). Run by `pnpm build` after Nitro, which
// empties the output directory first. The app does not serve them.
// Usage: node scripts/openapi.ts [outDir]   (default: .output/openapi)
import { mkdirSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { loadContract, REPO_ROOT } from "./lib/load-contract.ts";
import { generateOpenApi } from "./lib/openapi.ts";

const outDir = resolve(REPO_ROOT, process.argv[2] ?? ".output/openapi");
mkdirSync(outDir, { recursive: true });
const contract = await loadContract();
for (const audience of ["internal", "public"] as const) {
  const document = await generateOpenApi(contract, audience);
  const file = resolve(outDir, `openapi.${audience}.json`);
  writeFileSync(file, `${JSON.stringify(document, null, 2)}\n`);
  console.log(
    `openapi: ${file} (${Object.keys(document.paths ?? {}).length} paths)`,
  );
}
