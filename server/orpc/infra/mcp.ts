/**
 * The MCP server, generated from the contract: one tool per public procedure that declares
 * `meta.mcp.expose: true`. Tool name = `operationId`; description = summary, route description and
 * `meta.mcp.description`; input schema = the JSON Schema of the procedure's input; GET procedures
 * are read-only. A tool call runs the procedure in process through the router with the request's own
 * context, so `permission()` (credential, audience, project restriction) applies as for HTTP.
 * Stateless: a server is built per request, which also works on Workers.
 */
import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import { WebStandardStreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/webStandardStreamableHttp.js";
import {
  CallToolRequestSchema,
  ListToolsRequestSchema,
  type CallToolResult,
  type Tool,
} from "@modelcontextprotocol/sdk/types.js";
import type { AnyContractProcedure, AnyContractRouter } from "@orpc/contract";
import type { AnyProcedure, AnyRouter } from "@orpc/server";
import {
  ORPCError,
  call,
  isProcedure,
  traverseContractProcedures,
} from "@orpc/server";
import { ZodToJsonSchemaConverter } from "@orpc/zod/zod4";
import type { H3Event } from "h3";
import type { BaseContext } from "../base";
import { toApiError } from "./handler";

/** A tool and the procedure that runs it. */
interface McpTool {
  tool: Tool;
  procedure: AnyProcedure;
  path: readonly string[];
}

/** The JSON Schema object the converter returns. */
type JsonSchema = ReturnType<ZodToJsonSchemaConverter["convert"]>[1];

/** The properties and required names of an object schema, with its `allOf` members (`a.and(b)`) merged in. */
function flattenObject(json: JsonSchema | boolean): {
  properties: Record<string, object>;
  required: string[];
} {
  const properties: Record<string, object> = {};
  const required: string[] = [];
  if (typeof json === "boolean") return { properties, required };
  for (const [name, value] of Object.entries(json.properties ?? {})) {
    if (typeof value === "object") properties[name] = value;
  }
  required.push(...(json.required ?? []));
  for (const member of json.allOf ?? []) {
    const merged = flattenObject(member);
    Object.assign(properties, merged.properties);
    required.push(...merged.required);
  }
  return { properties, required };
}

/**
 * The JSON Schema of a procedure's input as one flat object schema (MCP requires `type: "object"`,
 * and clients read its `properties`, so an `allOf` of path and query objects is merged).
 */
function inputSchemaOf(procedure: AnyContractProcedure): Tool["inputSchema"] {
  const schema = procedure["~orpc"].inputSchema;
  if (schema === undefined) return { type: "object", properties: {} };
  const [, json] = new ZodToJsonSchemaConverter().convert(schema, {
    strategy: "input",
  });
  const { properties, required } = flattenObject(json);
  return { type: "object", properties, required: [...new Set(required)] };
}

/** The procedure that implements `path` in `router`, or undefined when there is none. */
function procedureAt(
  router: AnyRouter,
  path: readonly string[],
): AnyProcedure | undefined {
  let node: unknown = router;
  for (const key of path) {
    if (typeof node !== "object" || node === null) return undefined;
    node = Object.entries(node).find(([name]) => name === key)?.[1];
  }
  return isProcedure(node) ? node : undefined;
}

/**
 * The tools of the contract: the public procedures that declare `meta.mcp.expose: true`, each with
 * the implementation `router` has for it. (An implemented router hides its contract from
 * `traverseContractProcedures`, so the metadata comes from the contract and the code from the router.)
 */
export function buildMcpTools(
  contract: AnyContractRouter,
  router: AnyRouter,
): McpTool[] {
  const tools: McpTool[] = [];
  traverseContractProcedures({ router: contract, path: [] }, (found) => {
    const { route, meta } = found.contract["~orpc"];
    const procedure = procedureAt(router, found.path);
    if (
      procedure === undefined ||
      meta.audience !== "public" ||
      meta.mcp?.expose !== true ||
      route.operationId === undefined
    ) {
      return;
    }
    const description = [route.summary, route.description, meta.mcp.description]
      .filter((part): part is string => part !== undefined && part !== "")
      .join("\n\n");
    tools.push({
      tool: {
        name: route.operationId,
        description,
        inputSchema: inputSchemaOf(found.contract),
        annotations: { readOnlyHint: route.method === "GET" },
      },
      procedure,
      path: found.path,
    });
  });
  return tools;
}

/** A failed call as a tool result: the error code and message, never a protocol error. */
function errorResult(error: unknown): CallToolResult {
  const body =
    error instanceof ORPCError && error.defined
      ? { code: error.code, message: error.message, data: error.data }
      : { code: "INTERNAL", message: "Internal error" };
  return {
    isError: true,
    content: [{ type: "text", text: JSON.stringify(body) }],
  };
}

/** Runs one tool in process and returns its result (the output as JSON text) or its error. */
async function callTool(
  entry: McpTool,
  args: Record<string, unknown>,
  event: H3Event,
): Promise<CallToolResult> {
  try {
    const context: BaseContext = { event };
    const output: unknown = await call(entry.procedure, args, { context });
    return {
      content: [{ type: "text", text: JSON.stringify(output ?? null) }],
    };
  } catch (error) {
    return errorResult(toApiError(error, event, entry.path));
  }
}

/** The MCP server for one request, with the tools of `router`. */
function createMcpServer(
  tools: readonly McpTool[],
  event: H3Event,
  version: string,
): Server {
  const server = new Server(
    { name: "ctxflow", version },
    { capabilities: { tools: {} } },
  );
  const byName = new Map(tools.map((entry) => [entry.tool.name, entry]));
  server.setRequestHandler(ListToolsRequestSchema, () => ({
    tools: tools.map((entry) => entry.tool),
  }));
  server.setRequestHandler(CallToolRequestSchema, async (request) => {
    const entry = byName.get(request.params.name);
    if (entry === undefined) {
      return errorResult(
        new ORPCError("NOT_FOUND", {
          defined: true,
          message: `Unknown tool ${request.params.name}`,
        }),
      );
    }
    return callTool(entry, request.params.arguments ?? {}, event);
  });
  return server;
}

/** Answers one MCP request (Streamable HTTP, JSON responses, no session). */
export async function handleMcpRequest(
  tools: readonly McpTool[],
  event: H3Event,
  request: Request,
  version: string,
): Promise<Response> {
  const server = createMcpServer(tools, event, version);
  const transport = new WebStandardStreamableHTTPServerTransport({
    sessionIdGenerator: undefined,
    enableJsonResponse: true,
  });
  await server.connect(transport);
  return transport.handleRequest(request);
}
