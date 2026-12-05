import { withClientIp } from "../../auth/client-ip";
import { isLastOwnerViolation } from "../../utils/db-errors";

/**
 * Better Auth handler: every /api/auth/* request. Better Auth rethrows what is not its own API
 * error (`onAPIError.throw`), so the database's last-owner rule (the last-owner rule, a concurrent change the
 * guard could not see) answers 409 here instead of 500.
 */
export default defineEventHandler(async (event) => {
  try {
    return await useAuth().handler(
      withClientIp(toWebRequest(event), event.context.clientIp),
    );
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
