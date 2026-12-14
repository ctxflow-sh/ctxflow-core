import { os as base } from "@orpc/server";
import type {
  ErrorMap,
  Middleware,
  ORPCErrorConstructorMap,
} from "@orpc/server";
import type { Permissions } from "#shared/access";
import {
  instanceAdminErrors,
  sessionErrors,
  tenantErrors,
} from "#shared/contract/errors";
import { viaH3 } from "./h3-bridge";
import type { BaseContext } from "./base";
import { requirePermission } from "../utils/require-permission";
import { isInstanceAdmin } from "../utils/require-instance-admin";
import { requireSession } from "../utils/require-session";
import type { AuthSession } from "../utils/require-session";
import type { TenantContext } from "../utils/require-permission";
import type { ProcedureMeta } from "#shared/contract/conventions";

/**
 * What a middleware that raises the errors `TErrors` is typed as. oRPC types the result of
 * `.middleware()` with an open error map, so `.use()` would accept it on a procedure that does
 * not declare the errors; this type puts the requirement back: `.use(session())` fails to compile
 * unless the procedure has `.errors(sessionErrors)` (or a superset, like `tenantErrors`) in its
 * contract.
 */
type NeedsErrors<
  TErrors extends ErrorMap,
  TOut extends Record<string, unknown>,
  TOutput,
> = Middleware<
  BaseContext,
  TOut,
  unknown,
  TOutput,
  ORPCErrorConstructorMap<TErrors>,
  ProcedureMeta
>;

/** Middleware builders: the mount's context and the errors each kind of check raises. */
const withSessionErrors = base.$context<BaseContext>().errors(sessionErrors);
const withInstanceAdminErrors = base
  .$context<BaseContext>()
  .errors(instanceAdminErrors);
const withTenantErrors = base.$context<BaseContext>().errors(tenantErrors);

/** Adds `context.auth`: the Better Auth session and user. 401 without a session (declare `sessionErrors`). */
export function session<TOutput>(): NeedsErrors<
  typeof sessionErrors,
  { auth: AuthSession },
  TOutput
> {
  return withSessionErrors.middleware(async ({ context, next, errors }) => {
    const auth = await viaH3(errors, () => requireSession(context.event));
    return next({ context: { auth } });
  });
}

/**
 * `session()` that also requires an instance admin (`CTXFLOW_INSTANCE_ADMINS`): 401 without a
 * session, 403 for any other user (declare `instanceAdminErrors`).
 */
export function instanceAdmin<TOutput>(): NeedsErrors<
  typeof instanceAdminErrors,
  { auth: AuthSession },
  TOutput
> {
  return withInstanceAdminErrors.middleware(
    async ({ context, next, errors }) => {
      const auth = await viaH3(errors, () => requireSession(context.event));
      if (!isInstanceAdmin(auth.user)) throw errors.FORBIDDEN();
      return next({ context: { auth } });
    },
  );
}

/**
 * Adds `context.tenant`: user, active organization (the tenant of every query) and role, when the
 * role holds `permissions`. 401 without a session, 409 without an active organization, 403 for a
 * non-member or a role that lacks them. It is `requirePermission` of the h3 routes, not a copy.
 */
export function permission<TOutput>(
  permissions: Permissions,
): NeedsErrors<typeof tenantErrors, { tenant: TenantContext }, TOutput> {
  return withTenantErrors.middleware(async ({ context, next, errors }) => {
    const tenant = await viaH3(errors, () =>
      requirePermission(context.event, permissions),
    );
    return next({ context: { tenant } });
  });
}
