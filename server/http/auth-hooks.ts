/**
 * The Better Auth boundary: its request hooks and the translation of domain refusals into
 * `APIError`, which Better Auth answers itself. The checks live in `server/auth/auth.service.ts`
 * and throw `DomainError`; only here do they become `APIError`.
 */
import {
  APIError,
  createAuthMiddleware,
  getSessionFromCtx,
  isStateful,
} from "better-auth/api";
import { z } from "zod";
import { memberChangeBodySchema } from "#shared/tenancy";
import { findDeletedOrganizationIds } from "../auth/auth.repo";
import { MEMBER_ENDPOINTS } from "../auth/auth.rules";
import {
  assertMemberChangeAllowed,
  assertOrganizationsLive,
  assertUserAccountDeletable,
  type OrganizationRefs,
} from "../auth/auth.service";
import {
  MailDeliveryError,
  MailNotConfiguredError,
} from "../auth/mail-delivery-error";
import { deleteAccountMailError } from "../auth/send-delete-account";
import {
  limitDynamicRegistration,
  type OAuthConfig,
  type OAuthIdentity,
} from "../oauth/oauth.rules";
import {
  dynamicRegistrationRoom,
  revokeOrganizationGrants,
} from "../oauth/oauth.service";
import { DomainError } from "../errors";
import { mailConfigured } from "../mail";
import { log } from "../log";

type HookContext = Parameters<Parameters<typeof createAuthMiddleware>[0]>[0];

/**
 * Runs `run` and turns the refusals that Better Auth must answer itself into its own error: a
 * 403/409 `DomainError` keeps its status and message, a failed mail is a 500 with its message. Any
 * other `DomainError` (`limit_reached`) goes on as it is: `server/api/auth/[...all].ts` maps it.
 */
export async function asApiError<T>(run: () => Promise<T>): Promise<T> {
  try {
    return await run();
  } catch (error) {
    if (error instanceof DomainError) {
      switch (error.code) {
        case "FORBIDDEN":
          throw new APIError("FORBIDDEN", { message: error.message });
        case "CONFLICT":
          throw new APIError("CONFLICT", { message: error.message });
        default:
          throw error;
      }
    }
    if (error instanceof MailNotConfiguredError) {
      throw new APIError("NOT_IMPLEMENTED", { message: error.message });
    }
    if (error instanceof MailDeliveryError) {
      throw new APIError("INTERNAL_SERVER_ERROR", { message: error.message });
    }
    throw error;
  }
}

/** Code of the 400 for a password change to the same password. */
const PASSWORD_UNCHANGED_CODE = "PASSWORD_UNCHANGED";

const passwordChangeSchema = z.object({
  currentPassword: z.string(),
  newPassword: z.string(),
});

/** 400 when a password change keeps the same password; Better Auth does not compare them. */
function assertPasswordChanged(body: unknown): void {
  const parsed = passwordChangeSchema.safeParse(body);
  if (
    parsed.success &&
    parsed.data.newPassword === parsed.data.currentPassword
  ) {
    throw new APIError("BAD_REQUEST", {
      message: "The new password is the same as the current one.",
      code: PASSWORD_UNCHANGED_CODE,
    });
  }
}

const orgRefSchema = z.object({
  organizationId: z.string().optional(),
  organizationSlug: z.string().optional(),
});

/** The organization ids and slugs that the body and the query of the request name. */
function organizationRefs(ctx: HookContext): OrganizationRefs {
  const body = orgRefSchema.safeParse(ctx.body);
  const query = orgRefSchema.safeParse(ctx.query);
  const refs = [body, query].flatMap((r) => (r.success ? [r.data] : []));
  return {
    ids: refs.flatMap((r) => (r.organizationId ? [r.organizationId] : [])),
    slugs: refs.flatMap((r) =>
      r.organizationSlug ? [r.organizationSlug] : [],
    ),
  };
}

/**
 * The limits of a dynamic client registration (`POST /oauth2/register`, open to anyone): a public
 * client, a redirect to the user's own machine or to an allowed host, no key material, and room
 * for one more (counted in the database). The fields it forces are merged over the request.
 */
async function limitRegistration(ctx: HookContext, oauth: OAuthConfig) {
  const limited = limitDynamicRegistration(ctx.body, oauth.dcr.redirectHosts);
  if (!limited.ok) {
    throw new APIError("BAD_REQUEST", {
      error: limited.refusal.error,
      error_description: limited.refusal.description,
    });
  }
  if (!(await dynamicRegistrationRoom())) {
    throw new APIError("TOO_MANY_REQUESTS", {
      error: "temporarily_unavailable",
      error_description:
        "too many clients registered recently, try again later",
    });
  }
  return { context: { body: limited.overrides } };
}

/**
 * An authorization request with no `resource` (RFC 8707) is made for the MCP server. Without it the plugin issues an opaque token that neither the MCP server nor the REST API
 * accepts, and most MCP clients do not send the parameter.
 */
function defaultResources(ctx: HookContext, identity: OAuthIdentity) {
  const query: unknown = ctx.query;
  const given =
    typeof query === "object" && query !== null && "resource" in query
      ? query.resource
      : undefined;
  if (given !== undefined && given !== "") return undefined;
  return {
    context: {
      query: { resource: [identity.mcpResource] },
    },
  };
}

/**
 * 404 when a signed-in user opens the delete link of another user; the token stays. The session is
 * read as the library reads it for this endpoint (no cookie cache with a server session store), and
 * the error is the one it throws for an invalid token (`BASE_ERROR_CODES.INVALID_TOKEN`, which
 * `better-auth` does not re-export).
 */
async function assertDeleteTokenOwner(ctx: HookContext): Promise<void> {
  const current = await getSessionFromCtx(ctx, {
    disableCookieCache: isStateful(ctx),
  });
  const token: unknown = ctx.query?.token;
  if (!current || typeof token !== "string") return;
  const found = await ctx.context.internalAdapter.findVerificationValue(
    `delete-account-${token}`,
  );
  if (found && found.value !== current.user.id) {
    throw new APIError("NOT_FOUND", {
      message: "Invalid token",
      code: "INVALID_TOKEN",
    });
  }
}

/** The `before` hook: the limits of a dynamic registration, the default resources of an authorization, the sole-owner rule of an account delete, deleted organizations, the member-change rules. */
export function beforeHook(oauth: OAuthConfig, identity: OAuthIdentity) {
  return createAuthMiddleware((ctx) =>
    asApiError(async () => {
      // The reset link of an email we do not send: its path has a parameter, so `disabledPaths` cannot close it.
      if (ctx.path === "/reset-password/:token") {
        throw new APIError("NOT_FOUND", { message: "Not found" });
      }
      if (ctx.path === "/change-password") {
        assertPasswordChanged(ctx.body);
        // Every other session of the user ends with the change, whatever the client asked for.
        return { context: { body: { revokeOtherSessions: true } } };
      }
      if (ctx.path === "/oauth2/register") return limitRegistration(ctx, oauth);
      if (ctx.path === "/oauth2/authorize") {
        return defaultResources(ctx, identity);
      }
      // the sole-owner rule at the request, so the user learns it before an email is sent.
      if (ctx.path === "/delete-user") {
        // Refused before Better Auth stores the token: it sends the mail in the background and
        // would answer success whatever the sender throws.
        if (!mailConfigured()) throw deleteAccountMailError();
        const current = await getSessionFromCtx(ctx);
        if (current) await assertUserAccountDeletable(current.user.id);
        return;
      }
      // The delete link of another user: Better Auth consumes the token before it compares the
      // user, so the real user would lose it. Refuse here and leave the token.
      if (ctx.path === "/delete-user/callback") {
        await assertDeleteTokenOwner(ctx);
        return;
      }
      // An organization marked deleted answers no organization endpoint (its members lose
      // access at once).
      if (ctx.path.startsWith("/organization/")) {
        await assertOrganizationsLive(
          organizationRefs(ctx),
          async () =>
            (await getSessionFromCtx(ctx))?.session.activeOrganizationId ??
            undefined,
        );
      }
      // the last-owner and admin-owner rules run before Better Auth's own checks, which answer 400 or 401 instead.
      if (!MEMBER_ENDPOINTS.some((p) => p === ctx.path)) return;
      const current = await getSessionFromCtx(ctx);
      const body = memberChangeBodySchema.safeParse(ctx.body);
      // Without a session or a valid body Better Auth answers 401 / 400 itself.
      if (!current || !body.success) return;
      // Better Auth treats an empty id as missing and falls back to the active organization.
      const organizationId =
        body.data.organizationId || current.session.activeOrganizationId;
      if (!organizationId) return;
      await assertMemberChangeAllowed({
        ...body.data,
        path: ctx.path,
        actorUserId: current.user.id,
        organizationId,
      });
    }),
  );
}

const organizationListSchema = z.array(z.looseObject({ id: z.string() }));

/** Revokes the OAuth grants of a user in an organization; a failure is logged (ids only) and rethrown. */
export async function revokeGrantsLogged(
  userId: string,
  organizationId: string,
  path: string,
): Promise<void> {
  try {
    await revokeOrganizationGrants(userId, organizationId);
  } catch (error) {
    log.error(
      "auth: revoking OAuth grants of a member failed",
      { path, userId, organizationId },
      error,
    );
    throw error;
  }
}

/** The member a leave returns, or the `member` a removal returns. */
const memberRefSchema = z.object({
  userId: z.string(),
  organizationId: z.string(),
});
const removedMemberSchema = z
  .union([memberRefSchema, z.object({ member: memberRefSchema })])
  .transform((value) => ("member" in value ? value.member : value));

/**
 * The `after` hook: a deleted organization stays out of the user's list until the purge removes its
 * rows; a user who left an organization or was removed from it loses their OAuth grants there. Better
 * Auth removes the member in its own call, so the revoke follows it (the access is already refused
 * meanwhile: the token needs a live membership).
 */
export function afterHook() {
  return createAuthMiddleware(async (ctx) => {
    if (
      ctx.path === "/organization/leave" ||
      ctx.path === "/organization/remove-member"
    ) {
      const removed = removedMemberSchema.safeParse(ctx.context.returned);
      if (!removed.success) return;
      const { userId, organizationId } = removed.data;
      await revokeGrantsLogged(userId, organizationId, ctx.path);
      return;
    }
    if (ctx.path !== "/organization/list") return;
    const returned = organizationListSchema.safeParse(ctx.context.returned);
    if (!returned.success || returned.data.length === 0) return;
    const deleted = await findDeletedOrganizationIds(
      returned.data.map((o) => o.id),
    );
    if (deleted.size === 0) return;
    return ctx.json(returned.data.filter((o) => !deleted.has(o.id)));
  });
}
