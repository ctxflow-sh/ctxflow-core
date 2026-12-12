/**
 * The one rule of the transport. An HTTP call whose parent is a carrier is how a model or an MCP
 * server was reached, not an operation of any tool: reads fold it under its carrier, and it never
 * counts as read or write of the tool that ran before or around it. A carrier is
 * - a model call: a span with an LLM operation (model transport); or
 * - an MCP client span: the client side of an MCP request, a tool row with a server name or an MCP
 *   call made by a client (MCP transport).
 * The rule is the parent link, not time: an HTTP call that only overlaps a carrier in time (a
 * parallel call) is a call of its own.
 *
 * Two forms of the same rule: `transportCarrierOf` for rows in memory, `isTransportCarrierSql` (the
 * carrier test, over the columns of a row alias) for the SQL readers.
 */
import { sql, type SQL } from "drizzle-orm";

/** The columns of a span that tell whether it is a carrier. */
export interface CarrierColumns {
  spanId: string;
  llmOperation: string | null;
  toolSide: string | null;
  toolServer: string | null;
  appProtocol: string | null;
  appSide: string | null;
}

/** True when the row is a model call: it has an LLM operation. */
export const isModelCallRow = (r: Pick<CarrierColumns, "llmOperation">) =>
  r.llmOperation !== null;

/** True when the row is the client side of an MCP request. */
export const isMcpClientRow = (
  r: Pick<
    CarrierColumns,
    "toolSide" | "toolServer" | "appProtocol" | "appSide"
  >,
): boolean =>
  (r.toolSide === "client" && r.toolServer !== null) ||
  (r.appProtocol === "mcp" && r.appSide === "client");

/** The carrier that holds the HTTP call `http` (its parent, when that is a carrier), if any. */
export function transportCarrierOf<R extends CarrierColumns>(
  http: { parentSpanId: string | null },
  rows: readonly R[],
): R | undefined {
  if (http.parentSpanId === null) return undefined;
  return rows.find(
    (r) =>
      r.spanId === http.parentSpanId &&
      (isModelCallRow(r) || isMcpClientRow(r)),
  );
}

/** The three kinds of carrier in SQL, over unqualified columns (or the columns of a row alias): the readers narrow each from the CTE that already holds it. */
export const carrierSql = (
  alias = "",
): Record<"model" | "mcpTool" | "mcpRequest", SQL> => {
  const a = sql.raw(alias === "" ? "" : `${alias}.`);
  return {
    model: sql`${a}llm_operation is not null`,
    mcpTool: sql`(${a}tool_side = 'client' and ${a}tool_server is not null)`,
    mcpRequest: sql`(${a}app_protocol = 'mcp' and ${a}app_side = 'client')`,
  };
};

/** {@link isModelCallRow} and {@link isMcpClientRow} in SQL, over the columns of the row alias `alias`. */
export const isTransportCarrierSql = (alias: string): SQL => {
  const c = carrierSql(alias);
  return sql`(${c.model} or ${c.mcpTool} or ${c.mcpRequest})`;
};
