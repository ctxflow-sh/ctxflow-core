import { safeTarget } from "../../shared/operation-access";
import type { Attributes } from "../normalize/types";
import { nonEmpty } from "../normalize/values";

/** Longest route or path kept. */
const MAX_TARGET = 1024;
const MCP_TOOLS_CALL = "tools/call";

/**
 * The safe facts of an incoming request, as stored in the `app_*` columns of `span`. For an MCP
 * request `appTarget` is the tool of a `tools/call`.
 */
export interface RequestFacts {
  appProtocol: "http" | "mcp" | null;
  appOperation: string | null;
  appTarget: string | null;
  appStatusCode: number | null;
}

const NONE: RequestFacts = {
  appProtocol: null,
  appOperation: null,
  appTarget: null,
  appStatusCode: null,
};

/** Non-empty string attribute of the first key that has one (new key first). */
function first(attrs: Attributes, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const v = nonEmpty(attrs.string(key));
    if (v !== undefined) return v;
  }
  return undefined;
}

/** Tool of an MCP `tools/call` server span: `gen_ai.tool.name`, else the span name `tools/call <tool>`. */
function toolOf(spanName: string, attrs: Attributes): string | undefined {
  const named = first(attrs, "gen_ai.tool.name");
  if (named !== undefined) return named;
  const mark = `${MCP_TOOLS_CALL} `;
  return spanName.startsWith(mark)
    ? nonEmpty(spanName.slice(mark.length).trim())
    : undefined;
}

/**
 * What a SERVER span says about the request it serves: the HTTP method, the route template (else
 * the path, query and fragment cut off) and the status code; for an MCP server span the method and,
 * for `tools/call`, the tool. Nothing else is read: no URL with its query, no header, no argument.
 * Other span kinds give nothing.
 */
export function requestOf(
  kind: string,
  spanName: string,
  attrs: Attributes,
): RequestFacts {
  if (kind !== "server") return NONE;
  const mcpMethod = first(attrs, "mcp.method.name");
  if (mcpMethod !== undefined) {
    const tool =
      mcpMethod === MCP_TOOLS_CALL ? toolOf(spanName, attrs) : undefined;
    return {
      ...NONE,
      appProtocol: "mcp",
      appOperation: mcpMethod,
      appTarget: tool ?? null,
    };
  }
  const method = first(attrs, "http.request.method", "http.method");
  if (method === undefined) return NONE;
  const raw = first(attrs, "http.route", "url.path", "http.target");
  const target = raw === undefined ? undefined : nonEmpty(safeTarget(raw));
  const code =
    attrs.number("http.response.status_code") ??
    attrs.number("http.status_code");
  return {
    ...NONE,
    appProtocol: "http",
    appOperation: method.toUpperCase().slice(0, 16),
    appTarget: target === undefined ? null : target.slice(0, MAX_TARGET),
    appStatusCode:
      code !== undefined && Number.isInteger(code) && code >= 100 && code <= 599
        ? code
        : null,
  };
}
