import { os as base } from "@orpc/server";
import type { Permissions } from "#shared/access";
import { tenantErrors } from "#shared/contract/errors";
import { viaH3 } from "./h3-bridge";
import type { BaseContext } from "./base";
import { requirePermission } from "../utils/require-permission";
import { requireSession } from "../utils/require-session";

/** Middleware builder: the mount's context and the errors the auth checks raise (declare `tenantErrors` on the procedure). */
const withAuthErrors = base.$context<BaseContext>().errors(tenantErrors);

/** Adds `context.auth`: the Better Auth session and user. 401 without a session. */
export const session = withAuthErrors.middleware(
  async ({ context, next, errors }) => {
    const auth = await viaH3(errors, () => requireSession(context.event));
    return next({ context: { auth } });
  },
);

/**
 * Adds `context.tenant`: user, active organization (the tenant of every query) and role, when the
 * role holds `permissions`. 401 without a session, 409 without an active organization, 403 for a
 * non-member or a role that lacks them. It is `requirePermission` of the h3 routes, not a copy.
 */
export function permission(permissions: Permissions) {
  return withAuthErrors.middleware(async ({ context, next, errors }) => {
    const tenant = await viaH3(errors, () =>
      requirePermission(context.event, permissions),
    );
    return next({ context: { tenant } });
  });
}
