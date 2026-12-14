// Loads the OpenAPI generator (`server/orpc/infra/openapi.ts`), which the server also uses to serve
// `GET /api/v1/openapi.json`, into a script. The scripts project does not type-check `server/`, so
// the signature is declared here.
import type { AnyContractRouter } from "@orpc/contract";
import { loadModule } from "./load-contract.ts";

/** The part of the generated document the scripts read. */
export interface OpenApiDocument {
  paths?: Record<string, unknown>;
}

/** Same shape as `generateOpenApi` of `server/orpc/infra/openapi.ts`. */
export type OpenApiGenerator = (
  contract: AnyContractRouter,
  audience: "internal" | "public",
  version: string,
) => Promise<OpenApiDocument>;

/** The `generateOpenApi` export of `server/orpc/infra/openapi.ts`. Throws when it is missing. */
export async function loadOpenApiGenerator(): Promise<OpenApiGenerator> {
  const loaded = await loadModule("server/orpc/infra/openapi.ts", "openapi");
  if (
    typeof loaded !== "object" ||
    loaded === null ||
    !("generateOpenApi" in loaded) ||
    !isGenerator(loaded.generateOpenApi)
  ) {
    throw new Error("server/orpc/infra/openapi.ts must export generateOpenApi");
  }
  return loaded.generateOpenApi;
}

/** True for the generator function. */
function isGenerator(value: unknown): value is OpenApiGenerator {
  return typeof value === "function";
}
