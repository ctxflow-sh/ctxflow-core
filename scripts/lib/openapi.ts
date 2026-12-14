// Builds OpenAPI 3.1 documents from the contract (the one place that knows how).
import { OpenAPIGenerator } from "@orpc/openapi";
import { ZodToJsonSchemaConverter } from "@orpc/zod/zod4";
import type { AnyContractRouter } from "@orpc/contract";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { REPO_ROOT } from "./load-contract.ts";

/** The OpenAPI document type the generator returns. */
export type OpenApiDocument = Awaited<ReturnType<OpenAPIGenerator["generate"]>>;

/** Which document to build: the public one has only `done` procedures with `meta.audience` `public`. */
type Audience = "internal" | "public";

/** The document of every procedure (`internal`) or only the released public ones (`public`), served under `/api`. */
export async function generateOpenApi(
  contract: AnyContractRouter,
  audience: Audience,
): Promise<OpenApiDocument> {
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
  const generator = new OpenAPIGenerator({
    schemaConverters: [new ZodToJsonSchemaConverter()],
  });
  return generator.generate(contract, {
    info: { title: "ctxflow API", version },
    servers: [{ url: "/api" }],
    filter: ({ contract: procedure }) =>
      audience === "internal" ||
      (procedure["~orpc"].meta.status === "done" &&
        procedure["~orpc"].meta.audience === "public"),
  });
}
