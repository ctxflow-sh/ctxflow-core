import { os as base } from "@orpc/server";
import type { Middleware, ORPCErrorConstructorMap } from "@orpc/server";
import type { Permissions } from "#shared/access";
import { tenantErrors } from "#shared/contract/errors";
import { viaH3 } from "./h3-bridge";
import type { BaseContext } from "./base";
import { requirePermission } from "../utils/require-permission";
import { requireSession } from "../utils/require-session";
import type { AuthSession } from "../utils/require-session";
import type { TenantContext } from "../utils/require-permission";
import type { ProcedureMeta } from "#shared/contract/conventions";

/**
 * What a middleware that raises the tenant errors is typed as. oRPC types the result of
 * `.middleware()` with an open error map, so `.use()` would accept it on a procedure that does
 * not declare the errors; this type puts the requirement back: `.use(session())` fails to compile
 * unless the procedure has `.errors(tenantErrors)` in its contract.
 */
type NeedsTenantErrors<
  TOut extends Record<string, unknown>,
  TOutput,
> = Middleware<
  BaseContext,
  TOut,
  unknown,
  TOutput,
  ORPCErrorConstructorMap<typeof tenantErrors>,
  ProcedureMeta
>;

/** Middleware builder: the mount's context and the errors the auth checks raise (declare `tenantErrors` on the procedure). */
const withAuthErrors = base.$context<BaseContext>().errors(tenantErrors);

/** Adds `context.auth`: the Better Auth session and user. 401 without a session. */
export function session<TOutput>(): NeedsTenantErrors<
  { auth: AuthSession },
  TOutput
> {
  return withAuthErrors.middleware(async ({ context, next, errors }) => {
    const auth = await viaH3(errors, () => requireSession(context.event));
    return next({ context: { auth } });
  });
}

/**
 * Adds `context.tenant`: user, active organization (the tenant of every query) and role, when the
 * role holds `permissions`. 401 without a session, 409 without an active organization, 403 for a
 * non-member or a role that lacks them. It is `requirePermission` of the h3 routes, not a copy.
 */
export function permission<TOutput>(
  permissions: Permissions,
): NeedsTenantErrors<{ tenant: TenantContext }, TOutput> {
  return withAuthErrors.middleware(async ({ context, next, errors }) => {
    const tenant = await viaH3(errors, () =>
      requirePermission(context.event, permissions),
    );
    return next({ context: { tenant } });
  });
}
