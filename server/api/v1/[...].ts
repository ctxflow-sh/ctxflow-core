import { createError, defineEventHandler, toWebRequest } from "h3";
import { apiHandler } from "../../orpc/infra/handler";

/**
 * The oRPC contract, served under `/api/v1` with the URLs the contract declares. It is the catch-all:
 * a file route of `server/api/v1/**` (the h3 handlers that have not moved yet, and the spec) and `/api/auth/**`
 * (Better Auth) are more specific, so Nitro's router picks them first. A path that no procedure
 * matches is a 404, answered in the error envelope by `server/error-handler.ts`.
 */
export default defineEventHandler(async (event) => {
  const { matched, response } = await apiHandler.handle(toWebRequest(event), {
    prefix: "/api/v1",
    context: { event },
  });
  if (!matched) {
    throw createError({ statusCode: 404, statusMessage: "Not found" });
  }
  return response;
});
