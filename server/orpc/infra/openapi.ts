/**
 * Builds the OpenAPI 3.1 documents from the contract: the one place that knows how. The build
 * script (`scripts/openapi.ts`) and the server (`GET /api/v1/openapi.json`) both call it. It lives
 * in the server because `@orpc/openapi` must not reach the SPA bundle.
 */
import type { AnyContractRouter } from "@orpc/contract";
import { OpenAPIGenerator } from "@orpc/openapi";
import { ZodToJsonSchemaConverter } from "@orpc/zod/zod4";

/** The OpenAPI document type the generator returns. */
export type OpenApiDocument = Awaited<ReturnType<OpenAPIGenerator["generate"]>>;

/** Which document to build: the public one has only `done` procedures with `meta.audience` `public`. */
export type OpenApiAudience = "internal" | "public";

/** The document of every procedure (`internal`) or only the released public ones (`public`), served under `/api/v1`. */
export async function generateOpenApi(
  contract: AnyContractRouter,
  audience: OpenApiAudience,
  version: string,
): Promise<OpenApiDocument> {
  const generator = new OpenAPIGenerator({
    schemaConverters: [new ZodToJsonSchemaConverter()],
  });
  return generator.generate(contract, {
    info: { title: "ctxflow API", version },
    servers: [{ url: "/api/v1" }],
    filter: ({ contract: procedure }) =>
      audience === "internal" ||
      (procedure["~orpc"].meta.status === "done" &&
        procedure["~orpc"].meta.audience === "public"),
  });
}
