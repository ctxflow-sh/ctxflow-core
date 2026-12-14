import { SmartCoercionPlugin } from "@orpc/json-schema";
import { getRequestURL } from "h3";
import { ORPCError, ValidationError, isDefinedError } from "@orpc/server";
import { OpenAPIHandler } from "@orpc/openapi/fetch";
import { ZodToJsonSchemaConverter } from "@orpc/zod/zod4";
import { log } from "../../log";
import type { BaseContext } from "../base";
import { router } from "../router";
import { toPublicIssues } from "./issues";

/**
 * The oRPC handler of `/api/v1`: REST routes as the contract declares them.
 * - `SmartCoercionPlugin` turns query strings into what the schema says (`"true"` into a boolean,
 *   `"25"` into a number), so contracts use `z.boolean()` and `z.number()`.
 * - Input that fails its schema becomes the catalogue's VALIDATION error (400, with `data.issues`)
 *   and anything that is not a declared error is logged here and answered as a bare 500.
 */
export const apiHandler = new OpenAPIHandler<BaseContext>(router, {
  plugins: [
    new SmartCoercionPlugin({
      schemaConverters: [new ZodToJsonSchemaConverter()],
    }),
  ],
  clientInterceptors: [
    async ({ next, context, path }) => {
      try {
        return await next();
      } catch (error) {
        if (
          error instanceof ORPCError &&
          error.code === "BAD_REQUEST" &&
          error.cause instanceof ValidationError
        ) {
          throw new ORPCError("VALIDATION", {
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
              route: getRequestURL(context.event).pathname,
              method: context.event.method,
              procedure: path.join("."),
              status: error instanceof ORPCError ? error.status : 500,
            },
            error,
          );
        }
        throw error;
      }
    },
  ],
});
