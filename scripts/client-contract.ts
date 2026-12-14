// Writes the contract the browser uses at runtime: the minified router (routes and error maps, no
// zod schemas) as JSON. The SPA gets its types from `import type` of the real contract, so the
// bundle holds no validation library and none of the server-side detail of the schemas.
// Generated, git-ignored; run by dev, build and typecheck.
// Usage: node scripts/client-contract.ts
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { minifyContractRouter } from "@orpc/contract";
import { loadContract, REPO_ROOT } from "./lib/load-contract.ts";

const file = resolve(REPO_ROOT, "app/src/generated/contract.min.json");
mkdirSync(dirname(file), { recursive: true });
writeFileSync(file, JSON.stringify(minifyContractRouter(await loadContract())));
