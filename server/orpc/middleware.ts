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
import type { BaseContext } from "./base";
import { requireCallerPermission } from "../http/require-permission";
import { isInstanceAdmin } from "../http/require-instance-admin";
import { requireSession } from "../http/require-session";
import type { AuthSession } from "../http/require-session";
import { forbidden, notFound } from "../errors";
import type { TenantContext } from "../utils/tenant-context";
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
  return withSessionErrors.middleware(async ({ context, next }) => {
    const auth = await requireSession(context.event);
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
      const auth = await requireSession(context.event);
      if (!isInstanceAdmin(auth.user)) throw errors.FORBIDDEN();
      return next({ context: { auth } });
    },
  );
}

/** The `audience` a procedure declares in its metadata, undefined when it declares none. */
function audienceOf(meta: unknown): unknown {
  return typeof meta === "object" && meta !== null && "audience" in meta
    ? meta.audience
    : undefined;
}

/** True when the procedure declares `scope: "project"` in its metadata. */
function isProjectScoped(meta: unknown): boolean {
  return (
    typeof meta === "object" &&
    meta !== null &&
    "scope" in meta &&
    meta.scope === "project"
  );
}

/** The `projectId` of a request input (path, query or body), when it carries one. */
function projectIdOf(input: unknown): string | undefined {
  return typeof input === "object" &&
    input !== null &&
    "projectId" in input &&
    typeof input.projectId === "string"
    ? input.projectId
    : undefined;
}

/**
 * Adds `context.tenant`: the caller (a user, or a service key), the organization (the tenant of every
 * query) and the role, when the role holds `permissions`. 401 without a session or a valid key, 409
 * without an active organization, 403 for a non-member or a role that lacks them. It is
 * `requireCallerPermission` of the h3 routes, not a copy.
 *
 * A request that proves who it is with a key (service key or personal token) or an OAuth access
 * token only reaches a procedure whose `audience` is `public`: any other one is a 403 (the
 * credential is valid but this is not an endpoint for them). A procedure with `scope: "organization"`
 * acts on the organization as a whole, so a key limited to one project is refused there with 403. A key limited to a project (`tenant.projectId`) gets a 404 for any other
 * project in the input, the same answer as for a project that does not exist; environments are
 * checked where they are read (`withEnvironment`) and the project list is filtered.
 */
export function permission<TOutput>(
  permissions: Permissions,
): NeedsErrors<typeof tenantErrors, { tenant: TenantContext }, TOutput> {
  return withTenantErrors.middleware(
    async ({ context, next, procedure }, input) => {
      const { tenant, credential } = await requireCallerPermission(
        context.event,
        permissions,
      );
      if (credential !== "session") {
        if (audienceOf(procedure["~orpc"].meta) !== "public") {
          throw forbidden("This endpoint does not accept API keys");
        }
        // Fail closed: a project-limited key reaches only procedures that declare `scope: "project"`.
        if (
          tenant.projectId !== undefined &&
          !isProjectScoped(procedure["~orpc"].meta)
        ) {
          throw forbidden(
            "This endpoint is not available to a key limited to one project",
          );
        }
        const requested = projectIdOf(input);
        if (
          tenant.projectId !== undefined &&
          requested !== undefined &&
          requested !== tenant.projectId
        ) {
          throw notFound("Project not found");
        }
      }
      return next({ context: { tenant } });
    },
  );
}
