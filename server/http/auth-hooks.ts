/**
 * The Better Auth boundary: its request hooks and the translation of domain refusals into
 * `APIError`, which Better Auth answers itself. The checks live in `server/auth/auth.service.ts`
 * and throw `DomainError`; only here do they become `APIError`.
 */
import {
  APIError,
  createAuthMiddleware,
  getSessionFromCtx,
} from "better-auth/api";
import { z } from "zod";
import { memberChangeBodySchema } from "#shared/tenancy";
import type { AuthDb } from "../auth/auth.repo";
import { findDeletedOrganizationIds } from "../auth/auth.repo";
import { MEMBER_ENDPOINTS } from "../auth/auth.rules";
import {
  assertMemberChangeAllowed,
  assertOrganizationsLive,
  assertUserAccountDeletable,
  type OrganizationRefs,
} from "../auth/auth.service";
import { MailDeliveryError } from "../auth/mail-delivery-error";
import { DomainError } from "../errors";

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
    if (error instanceof MailDeliveryError) {
      throw new APIError("INTERNAL_SERVER_ERROR", { message: error.message });
    }
    throw error;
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

/** The `before` hook: the sole-owner rule of an account delete, deleted organizations, the member-change rules. */
export function beforeHook(db: AuthDb) {
  return createAuthMiddleware((ctx) =>
    asApiError(async () => {
      // the sole-owner rule at the request, so the user learns it before an email is sent.
      if (ctx.path === "/delete-user") {
        const current = await getSessionFromCtx(ctx);
        if (current) await assertUserAccountDeletable(db, current.user.id);
        return;
      }
      // An organization marked deleted answers no organization endpoint (its members lose
      // access at once).
      if (ctx.path.startsWith("/organization/")) {
        await assertOrganizationsLive(
          db,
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
      await assertMemberChangeAllowed(db, {
        ...body.data,
        path: ctx.path,
        actorUserId: current.user.id,
        organizationId,
      });
    }),
  );
}

const organizationListSchema = z.array(z.looseObject({ id: z.string() }));

/** The `after` hook: a deleted organization stays out of the user's list until the purge removes its rows. */
export function afterHook(db: AuthDb) {
  return createAuthMiddleware(async (ctx) => {
    if (ctx.path !== "/organization/list") return;
    const returned = organizationListSchema.safeParse(ctx.context.returned);
    if (!returned.success || returned.data.length === 0) return;
    const deleted = await findDeletedOrganizationIds(
      db,
      returned.data.map((o) => o.id),
    );
    if (deleted.size === 0) return;
    return ctx.json(returned.data.filter((o) => !deleted.has(o.id)));
  });
}
