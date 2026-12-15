// Contract completeness gate. Fails when a procedure of the API contract is missing what a client,
// the server or the OpenAPI document needs: the route (method, path, operationId, tags, summary),
// its `meta.status`, `meta.audience`, an input and an output schema, a request schema for each path
// parameter and each query or body field in the generated document, a response for its success
// status and one for each error it declares, and the VALIDATION error when it takes anything beyond
// path parameters.
// A public procedure also needs `meta.scope` ("organization", "project" or "instance") and
// `meta.mcp`. An MCP-exposed procedure (`meta.mcp.expose: true`) must be public and a read: GET, or
// a POST listed in MCP_READ_ONLY_POST.
// Why: the document is the public promise of the API; a hole in it is found here, not by a user.
// Usage: pnpm check:contract
import type { ErrorMap } from "@orpc/contract";
import {
  contractEntries,
  loadContract,
  type ContractEntry,
} from "./lib/load-contract.ts";
import { loadOpenApiGenerator, type OpenApiDocument } from "./lib/openapi.ts";

/**
 * Procedures that the MCP server may expose although they are not GET. The MCP tools are read-only
 * by contract: a tool call runs with the caller's credential, and a client can be steered by the
 * recorded text of a tool result. A POST procedure belongs here only when it changes nothing (it
 * takes a body that does not fit a query string). Add a name with the reason; do not widen the rule.
 */
const MCP_READ_ONLY_POST = new Set<string>([
  // Looks up an end user by an identifier in the body, so the identifier stays out of URLs and logs.
  "searchEndUser",
]);

const failures: string[] = [];
const fail = (entry: ContractEntry, message: string): void => {
  failures.push(`${entry.name}: ${message}`);
};

/** The generated operation of a route, found by its method and path. */
function operationOf(
  document: OpenApiDocument,
  method: string,
  path: string,
): unknown {
  const item: unknown = document.paths?.[path];
  if (typeof item !== "object" || item === null) return undefined;
  return Object.entries(item).find(
    ([key]) => key === method.toLowerCase(),
  )?.[1];
}

/** Narrows an unknown JSON value to an object so a key can be read from it. */
function record(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null
    ? Object.fromEntries(Object.entries(value))
    : {};
}

/** True when a response of the document has a JSON body schema. */
function hasJsonSchema(response: unknown): boolean {
  const json = record(record(record(response).content)["application/json"]);
  return json.schema !== undefined;
}

const contract = await loadContract();
const generateOpenApi = await loadOpenApiGenerator();
const document = await generateOpenApi(contract, "internal", "0.0.0").catch(
  (error: unknown) => {
    // The generator throws on a path parameter the input schema does not have, among others.
    console.error(
      `contract cannot be documented: ${error instanceof Error ? error.message : String(error)}`,
    );
    process.exit(1);
  },
);
const entries = contractEntries(contract);
const seen = new Map<string, string>();

for (const entry of entries) {
  const def = entry.procedure["~orpc"];
  const { method, path, operationId, tags, summary } = def.route;
  if (method === undefined || path === undefined) {
    fail(entry, "route needs a method and a path");
    continue;
  }
  if (!operationId) fail(entry, "route needs an operationId");
  if (!tags || tags.length === 0) fail(entry, "route needs at least one tag");
  if (!summary) fail(entry, "route needs a summary");
  if (def.meta.status !== "planned" && def.meta.status !== "done") {
    fail(entry, 'meta.status must be "planned" or "done"');
  }
  if (def.meta.audience !== "public" && def.meta.audience !== "internal") {
    fail(entry, 'meta.audience must be "public" or "internal"');
  }
  const mcp: unknown = def.meta.mcp;
  if (def.meta.mcp?.expose === true) {
    if (def.meta.audience !== "public") {
      fail(entry, "an MCP-exposed procedure must have audience public");
    }
    if (method !== "GET" && !MCP_READ_ONLY_POST.has(operationId ?? "")) {
      fail(
        entry,
        `an MCP-exposed procedure must be a read (GET), but it is ${method}; if it only reads, add its operationId to MCP_READ_ONLY_POST`,
      );
    }
  }
  if (def.meta.audience === "public") {
    const scope: unknown = def.meta.scope;
    if (
      scope !== "organization" &&
      scope !== "project" &&
      scope !== "instance"
    ) {
      fail(
        entry,
        'a public procedure needs meta.scope: "organization", "project" or "instance"',
      );
    }
    if (
      typeof mcp !== "object" ||
      mcp === null ||
      !("expose" in mcp) ||
      typeof mcp.expose !== "boolean"
    ) {
      fail(entry, "a public procedure needs meta.mcp with a boolean `expose`");
    }
  } else if (mcp !== undefined) {
    fail(entry, "an internal procedure must not declare meta.mcp");
  }
  if (def.inputSchema === undefined) {
    fail(entry, "needs .input() (use `noInput` when it takes none)");
  }
  if (def.outputSchema === undefined) fail(entry, "needs .output()");
  for (const key of [`id ${operationId}`, `route ${method} ${path}`]) {
    const other = seen.get(key);
    if (other !== undefined) fail(entry, `${key} is also used by ${other}`);
    seen.set(key, entry.name);
  }

  const operation = record(operationOf(document, method, path));
  if (Object.keys(operation).length === 0) {
    fail(entry, `${method} ${path} is not in the generated document`);
    continue;
  }
  const parameters = Array.isArray(operation.parameters)
    ? operation.parameters.map(record)
    : [];
  const pathParams = path
    .split("/")
    .filter((part) => part.startsWith("{") && part.endsWith("}"))
    .map((part) => part.slice(1, -1));
  for (const name of pathParams) {
    const found = parameters.find(
      (p) => p.in === "path" && p.name === name && p.schema !== undefined,
    );
    if (!found) fail(entry, `path parameter {${name}} has no schema`);
  }
  const takesInput =
    parameters.some((p) => p.in !== "path") ||
    operation.requestBody !== undefined;
  if (takesInput && def.errorMap.VALIDATION === undefined) {
    fail(entry, "takes query or body fields: declare the VALIDATION error");
  }
  const responses = record(operation.responses);
  const success = String(def.route.successStatus ?? 200);
  if (!hasJsonSchema(responses[success])) {
    fail(entry, `no response schema for status ${success}`);
  }
  const declared: ErrorMap = def.errorMap;
  for (const [code, item] of Object.entries(declared)) {
    const status = item?.status;
    const response =
      status === undefined ? undefined : responses[String(status)];
    if (status === undefined) {
      fail(entry, `error ${code} needs an explicit status`);
    } else if (
      !hasJsonSchema(response) ||
      !JSON.stringify(response).includes(`"${code}"`)
    ) {
      fail(entry, `error ${code} (${status}) is not in the responses`);
    }
  }
}

if (failures.length > 0) {
  console.error(`contract incomplete (${failures.length}):`);
  for (const failure of failures) console.error(`  ${failure}`);
  process.exit(1);
}
console.log(`contract complete: ${entries.length} procedures`);
