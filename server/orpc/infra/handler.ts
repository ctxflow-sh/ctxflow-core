import { SmartCoercionPlugin } from "@orpc/json-schema";
import { getRequestURL } from "h3";
import type { H3Event } from "h3";
import { ORPCError, ValidationError, isDefinedError } from "@orpc/server";
import { OpenAPIHandler } from "@orpc/openapi/fetch";
import type {
  StandardHandlerOptions,
  StandardHandlerPlugin,
} from "@orpc/server/standard";
import { ZodToJsonSchemaConverter } from "@orpc/zod/zod4";
import { log } from "../../log";
import type { BaseContext } from "../base";
import { router } from "../router";
import { toPublicIssues } from "./issues";

/**
 * The error a caller of a procedure gets: input that fails its schema becomes the catalogue's
 * VALIDATION error (400, with `data.issues`); anything that is not a declared error is logged
 * (with the route and procedure) and kept as it is, for the caller to answer as a bare 500.
 * The HTTP handler and the MCP server both use it, so a failure reads the same on both.
 */
export function toApiError(
  error: unknown,
  event: H3Event,
  path: readonly string[],
): unknown {
  if (
    error instanceof ORPCError &&
    error.code === "BAD_REQUEST" &&
    error.cause instanceof ValidationError
  ) {
    return new ORPCError("VALIDATION", {
      defined: true,
      status: 400,
      message: error.message,
      data: { issues: toPublicIssues(error.cause.issues) },
    });
  }
  if (!isDefinedError(error)) {
    // Includes output validation failing: a handler that breaks its own contract.
    log.error(
      "request failed",
      {
        route: getRequestURL(event).pathname,
        method: event.method,
        procedure: path.join("."),
        status: error instanceof ORPCError ? error.status : 500,
      },
      error,
    );
  }
  return error;
}

/**
 * `SmartCoercionPlugin` for GET requests only. Only a GET reads its input from the query string,
 * where every value is text. The body of any other method is JSON with real types and stays strict:
 * a number sent as `"7"` fails validation instead of being converted. The path parameters of a
 * non-GET route are not coerced either: they stay strings. The GET-only rule relies on
 * `RouteDefinition` not exposing `inputStructure` (`shared/contract/conventions.ts`): every route
 * uses the compact structure, where path, query and body form one input object.
 *
 * It borrows the stock plugin's coercion interceptor, so `init` throws when the plugin no longer
 * provides one: a silent fallback would turn coercion off for every route.
 */
class QueryCoercionPlugin implements StandardHandlerPlugin<BaseContext> {
  private readonly inner = new SmartCoercionPlugin<BaseContext>({
    schemaConverters: [new ZodToJsonSchemaConverter()],
  });

  init(options: StandardHandlerOptions<BaseContext>): void {
    const probe: StandardHandlerOptions<BaseContext> = {};
    this.inner.init(probe);
    const [coerce] = probe.clientInterceptors ?? [];
    if (!coerce) {
      throw new Error(
        "SmartCoercionPlugin registered no client interceptor: GET coercion cannot be set up",
      );
    }
    options.clientInterceptors ??= [];
    options.clientInterceptors.unshift((opts) =>
      opts.context.event.method === "GET" ? coerce(opts) : opts.next(),
    );
  }
}

/**
 * The oRPC handler of `/api/v1`: REST routes as the contract declares them.
 * - `QueryCoercionPlugin` turns query strings into what the schema says (`"true"` into a boolean,
 *   `"25"` into a number), so contracts use `z.boolean()` and `z.number()`. JSON bodies are strict.
 * - Input that fails its schema becomes the catalogue's VALIDATION error (400, with `data.issues`)
 *   and anything that is not a declared error is logged here and answered as a bare 500.
 */
export const apiHandler = new OpenAPIHandler<BaseContext>(router, {
  plugins: [new QueryCoercionPlugin()],
  clientInterceptors: [
    async ({ next, context, path }) => {
      try {
        return await next();
      } catch (error) {
        throw toApiError(error, context.event, path);
      }
    },
  ],
});
