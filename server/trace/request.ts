import { safeTarget } from "../../shared/operation-access";
import {
  CALL_OPERATION,
  CALL_PROTOCOL,
  CALL_STATUS_CODE,
  CALL_TARGET,
  CALL_TARGET_TEMPLATE,
  CTXFLOW_TOOL_NAME,
} from "../semconv/generated";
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

const text = (attrs: Attributes, key: string): string | undefined =>
  nonEmpty(attrs.string(key));

/**
 * What a SERVER span says about the request it serves, from the `ctxflow.call.*` attributes: the HTTP method, the
 * route template (else the path, query and fragment cut off) and the status code; for an MCP server span the method
 * and, for `tools/call`, the tool (`ctxflow.tool.name`; the span name is never read). Nothing else is read: no URL
 * with its query, no header, no argument. Other span kinds give nothing.
 */
export function requestOf(kind: string, attrs: Attributes): RequestFacts {
  if (kind !== "server") return NONE;
  const protocol = text(attrs, CALL_PROTOCOL);
  const method = text(attrs, CALL_OPERATION);
  if (protocol === "mcp" && method !== undefined) {
    const tool =
      method === MCP_TOOLS_CALL ? text(attrs, CTXFLOW_TOOL_NAME) : undefined;
    return {
      ...NONE,
      appProtocol: "mcp",
      appOperation: method,
      appTarget: tool ?? null,
    };
  }
  if (protocol !== "http" || method === undefined) return NONE;
  const raw = text(attrs, CALL_TARGET_TEMPLATE) ?? text(attrs, CALL_TARGET);
  const target = raw === undefined ? undefined : nonEmpty(safeTarget(raw));
  const code = attrs.number(CALL_STATUS_CODE);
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
