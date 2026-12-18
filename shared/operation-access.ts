import { z } from "zod";

/**
 * Read or write of a call and the route template used to group calls. Pure: the
 * mapping tables, the precedence and the template heuristic live here and nowhere else.
 *
 * Precedence per operation: `ctxflow.data.operation` declared on the span itself, then
 * `graphql.operation.type`, then the HTTP method, the first database verb or the MCP method, then
 * `unknown`. A value outside the tables is ignored, never an error.
 */

/** `access` of an operation as stored in `span.app_access`. */
const ACCESS_VALUES = ["read", "write", "unknown"] as const;
export const operationAccessSchema = z.enum(ACCESS_VALUES);
export type OperationAccess = z.infer<typeof operationAccessSchema>;
/** What the app can declare with `ctxflow.data.operation`. */
const DECLARED_OPERATION_VALUES = [
  "read",
  "write",
  "update",
  "delete",
] as const;
export const declaredOperationSchema = z.enum(DECLARED_OPERATION_VALUES);
export type DeclaredOperation = z.infer<typeof declaredOperationSchema>;
/** What decided `access` (the UI says "by method" for `method`). */
const ACCESS_BASIS_VALUES = ["declared", "graphql", "method", "none"] as const;
export const accessBasisSchema = z.enum(ACCESS_BASIS_VALUES);
