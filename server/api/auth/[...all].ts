import { createError, defineEventHandler, toWebRequest } from "h3";
import { useAuth } from "../../utils/auth";
import { withClientIp } from "../../auth/client-ip";
import { isLastOwnerViolation } from "../../utils/db-errors";

/**
 * Better Auth handler: every /api/auth/* request. Better Auth rethrows what is not its own API
 * error (`onAPIError.throw`), so the database's last-owner rule (the last-owner rule, a concurrent change the
 * guard could not see) answers 409 here instead of 500.
 */
export default defineEventHandler(async (event) => {
  try {
    const response = await useAuth().handler(
      withClientIp(toWebRequest(event), event.context.clientIp),
    );
    // A returned `Response` carries its own headers and replaces the ones set by the
    // `/api` no-store middleware, so Better Auth's own `Cache-Control` is overridden here.
    const headers = new Headers(response.headers);
    headers.set("cache-control", "private, no-store");
    return new Response(response.body, {
      status: response.status,
      statusText: response.statusText,
      headers,
    });
  } catch (error) {
    if (isLastOwnerViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage:
          "The organization needs at least one owner: transfer ownership first.",
      });
    }
    throw error;
  }
});
