// Loads TypeScript modules of the repo into a script: the API contract (`loadContract`) or any
// other entry (`loadModule`). The sources import their siblings without file extensions and
// through `#shared`, which Node does not resolve, so esbuild bundles the entry first (npm packages
// stay external) and the script imports the result from `node_modules/.cache/contract/`.
import { mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { isContractProcedure } from "@orpc/contract";
import type { AnyContractProcedure, AnyContractRouter } from "@orpc/contract";
import { build } from "esbuild";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

/** True for a contract procedure or a tree of them (what `oc` builds and `implement` takes). */
function isContractRouter(value: unknown): value is AnyContractRouter {
  if (isContractProcedure(value)) return true;
  return (
    typeof value === "object" &&
    value !== null &&
    Object.values(value).every(isContractRouter)
  );
}

/** Bundles a module of the repo (see the header) and imports it; `name` names the bundle in the cache. */
export async function loadModule(
  entry: string,
  name: string,
): Promise<unknown> {
  const outfile = resolve(ROOT, `node_modules/.cache/contract/${name}.mjs`);
  mkdirSync(dirname(outfile), { recursive: true });
  await build({
    entryPoints: [resolve(ROOT, entry)],
    outfile,
    bundle: true,
    platform: "node",
    format: "esm",
    target: "node24",
    packages: "external",
    alias: { "#shared": resolve(ROOT, "shared") },
    logLevel: "warning",
  });
  return import(pathToFileURL(outfile).href);
}

/** The `contract` export of `shared/contract/index.ts`. Throws when it is not a contract router. */
export async function loadContract(): Promise<AnyContractRouter> {
  const loaded = await loadModule("shared/contract/index.ts", "contract");
  const contract =
    typeof loaded === "object" && loaded !== null && "contract" in loaded
      ? loaded.contract
      : undefined;
  if (!isContractRouter(contract)) {
    throw new Error("shared/contract/index.ts must export `contract`");
  }
  return contract;
}

/** The root of the repository, for scripts that write or read next to it. */
export const REPO_ROOT = ROOT;

/** One procedure of the contract with the dotted name it has in the router (`instance.health.get`). */
export interface ContractEntry {
  name: string;
  procedure: AnyContractProcedure;
}

/** Every procedure of a contract router, in declaration order. */
export function contractEntries(
  router: AnyContractRouter,
  prefix: readonly string[] = [],
): ContractEntry[] {
  if (isContractProcedure(router)) {
    return [{ name: prefix.join("."), procedure: router }];
  }
  return Object.entries(router).flatMap(([key, child]) =>
    contractEntries(child, [...prefix, key]),
  );
}
