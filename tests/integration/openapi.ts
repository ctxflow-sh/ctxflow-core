/**
 * The API spec the tests are checked against: `go/openapi.json`, the document the Go binary produces
 * (`ctxflow openapi`). It lists every operation with its audience, status and MCP flag.
 */
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { z } from "zod";

const operationSchema = z.object({
  operationId: z.string(),
  "x-status": z.enum(["planned", "done"]),
  "x-audience": z.enum(["public", "internal"]),
  "x-mcp-expose": z.boolean().optional(),
});

const documentSchema = z.object({
  paths: z.record(z.string(), z.record(z.string(), z.unknown())),
});

/** One operation of the spec: its route, operation id, audience, status and `x-mcp-expose`. */
export interface SpecOperation {
  /** `METHOD path`, the path under `/api/v1`. */
  key: string;
  operationId: string;
  method: string;
  status: "planned" | "done";
  audience: "public" | "internal";
  expose: boolean;
}

/** Every operation of `go/openapi.json`. */
export function specOperations(): SpecOperation[] {
  const file = fileURLToPath(new URL("../../go/openapi.json", import.meta.url));
  const doc = documentSchema.parse(JSON.parse(readFileSync(file, "utf8")));
  const found: SpecOperation[] = [];
  for (const [path, item] of Object.entries(doc.paths)) {
    for (const [method, raw] of Object.entries(item)) {
      const op = operationSchema.parse(raw);
      found.push({
        key: `${method.toUpperCase()} ${path}`,
        operationId: op.operationId,
        method: method.toUpperCase(),
        status: op["x-status"],
        audience: op["x-audience"],
        expose: op["x-mcp-expose"] === true,
      });
    }
  }
  return found;
}
