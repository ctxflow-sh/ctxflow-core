import { betterAuth } from "better-auth";
import { drizzleAdapter } from "better-auth/adapters/drizzle";
import {
  APIError,
  createAuthMiddleware,
  getSessionFromCtx,
} from "better-auth/api";
import { magicLink, organization } from "better-auth/plugins";
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import { z } from "zod";
import type { AuthProviders } from "#shared/instance";
import * as schema from "../db/schema";
import { ac, roles } from "#shared/access";
import {
  memberChangeBodySchema,
  organizationNameSchema,
} from "#shared/tenancy";
import { logLine } from "../log";
import { CLIENT_IP_HEADER } from "./client-ip";
import { sendInvitation } from "./send-invitation";
import { assertMemberChangeAllowed, MEMBER_ENDPOINTS } from "./member-guard";
import { assertMemberRoom } from "./member-limit";
import { sendMagicLink } from "./send-magic-link";
import { sendDeleteAccount } from "./send-delete-account";
import { DomainError } from "../errors";
import {
  accountOrganizations,
  prepareAccountDelete,
} from "../purge/purge.service";
import { assertAccountDeletable } from "../purge/purge.rules";

/**
 * The account delete flow raises a `DomainError` (CONFLICT: sole owner of an organization); Better
 * Auth answers with its own error, so this turns it at the Better Auth boundary, with the same message.
 */
async function asApiError<T>(run: () => Promise<T>): Promise<T> {
  try {
    return await run();
  } catch (error) {
    if (error instanceof DomainError && error.code === "CONFLICT") {
      throw new APIError("CONFLICT", { message: error.message });
    }
    throw error;
  }
}

/** Optional OAuth sign-in providers, each enabled by its two environment variables. */
const SOCIAL_PROVIDERS = {
  google: {
    id: "CTXFLOW_GOOGLE_CLIENT_ID",
    secret: "CTXFLOW_GOOGLE_CLIENT_SECRET",
  },
  github: {
    id: "CTXFLOW_GITHUB_CLIENT_ID",
    secret: "CTXFLOW_GITHUB_CLIENT_SECRET",
  },
} as const;
type SocialProvider = keyof typeof SOCIAL_PROVIDERS;

interface OAuthCredentials {
  clientId: string;
  clientSecret: string;
}

/** Credentials of `provider` from the environment; null unless both values are set. */
function oauthCredentials(provider: SocialProvider): OAuthCredentials | null {
  const env = SOCIAL_PROVIDERS[provider];
  const clientId = process.env[env.id];
  const clientSecret = process.env[env.secret];
  return clientId && clientSecret ? { clientId, clientSecret } : null;
}

/** Which optional sign-in providers are configured in the environment. */
export function enabledSocialProviders(): AuthProviders {
  return {
    google: oauthCredentials("google") !== null,
    github: oauthCredentials("github") !== null,
  };
}

const MIN_SECRET_LENGTH = 32;

/** Fails fast when BETTER_AUTH_SECRET is missing, short or a placeholder. */
export function assertAuthEnv(): void {
  const secret = process.env.BETTER_AUTH_SECRET ?? "";
  if (secret.length < MIN_SECRET_LENGTH || secret === "change-me") {
    throw new Error(
      `BETTER_AUTH_SECRET must be set to at least ${MIN_SECRET_LENGTH} characters (openssl rand -base64 32)`,
    );
  }
}

const LOCAL_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]"]);

/**
 * In a built server, BETTER_AUTH_URL must be an absolute URL (https unless localhost): without
 * it Better Auth builds emailed links from the request Host header, which a caller controls.
 */
export function assertBaseUrl(env: NodeJS.ProcessEnv = process.env): void {
  if (import.meta.dev) return;
  let url: URL;
  try {
    url = new URL(env.BETTER_AUTH_URL ?? "");
  } catch {
    throw new Error(
      "BETTER_AUTH_URL must be set to the public absolute URL of the app, e.g. https://ctxflow.example.com",
    );
  }
  const local = LOCAL_HOSTS.has(url.hostname);
  if (!(url.protocol === "https:" || (url.protocol === "http:" && local))) {
    throw new Error("BETTER_AUTH_URL must use https (http only for localhost)");
  }
}

/** Validates an organization name from a create or update request; throws 400 when invalid. */
function checkOrganizationName(name: string | undefined): string | undefined {
  if (name === undefined) return undefined;
  const parsed = organizationNameSchema.safeParse(name);
  if (!parsed.success) {
    throw new APIError("BAD_REQUEST", {
      message:
        "The organization name must be 1-80 characters, without control characters.",
    });
  }
  return parsed.data;
}

const organizationListSchema = z.array(z.looseObject({ id: z.string() }));

/** Ids of `ids` that are marked deleted. */
async function deletedOrganizationIds(
  db: PostgresJsDatabase<typeof schema>,
  ids: string[],
): Promise<Set<string>> {
  const rows = await db
    .select({ id: schema.organization.id })
    .from(schema.organization)
    .where(
      and(
        inArray(schema.organization.id, ids),
        sql`ctxflow_organization_deleted(${schema.organization.id})`,
      ),
    );
  return new Set(rows.map((r) => r.id));
}

const orgRefSchema = z.object({
  organizationId: z.string().optional(),
  organizationSlug: z.string().optional(),
});

/**
 * 403 when an organization endpoint points at an organization marked deleted: by id or slug (body
 * or query; Better Auth resolves either) or, with neither, the session's active one. A request
 * that names both is refused if either points at a marked organization.
 */
async function assertOrganizationLive(
  db: PostgresJsDatabase<typeof schema>,
  ctx: Parameters<Parameters<typeof createAuthMiddleware>[0]>[0],
): Promise<void> {
  const body = orgRefSchema.safeParse(ctx.body);
  const query = orgRefSchema.safeParse(ctx.query);
  const refs = [body, query].flatMap((r) => (r.success ? [r.data] : []));
  const ids = refs.flatMap((r) => (r.organizationId ? [r.organizationId] : []));
  const slugs = refs.flatMap((r) =>
    r.organizationSlug ? [r.organizationSlug] : [],
  );
  if (slugs.length > 0) {
    const rows = await db
      .select({ id: schema.organization.id })
      .from(schema.organization)
      .where(inArray(schema.organization.slug, slugs));
    ids.push(...rows.map((r) => r.id));
  }
  if (ids.length === 0) {
    const active = (await getSessionFromCtx(ctx))?.session.activeOrganizationId;
    if (active) ids.push(active);
  }
  if (ids.length === 0) return;
  if ((await deletedOrganizationIds(db, ids)).size > 0) {
    throw new APIError("FORBIDDEN", {
      message: "This organization was deleted.",
    });
  }
}

/**
 * Builds the Better Auth instance on top of a Drizzle client.
 * Secret and base URL come from BETTER_AUTH_SECRET / BETTER_AUTH_URL.
 */
export function createAuth(db: PostgresJsDatabase<typeof schema>) {
  const google = oauthCredentials("google");
  const github = oauthCredentials("github");
  return betterAuth({
    // Same JSON lines as the rest of the server in production; the dev console keeps the default.
    logger: import.meta.dev
      ? undefined
      : {
          log: (level, message, ...args) =>
            logLine(
              level,
              `auth: ${message}`,
              {},
              args.find((arg): arg is Error => arg instanceof Error),
            ),
        },
    advanced: {
      ipAddress: { ipAddressHeaders: [CLIENT_IP_HEADER] },
      // Session and user in one query: one database round trip less per request.
      database: { joins: true },
    },
    rateLimit: {
      // Better Auth enables it only when NODE_ENV=production; a built server always limits.
      enabled: !import.meta.dev,
      customRules: {
        "/organization/invite-member": { window: 60, max: 10 },
      },
    },
    // Non-API errors (a database error) are rethrown to the route, which maps the ones it knows.
    onAPIError: { throw: true },
    database: drizzleAdapter(db, { provider: "pg", schema }),
    socialProviders: {
      ...(google === null ? {} : { google }),
      ...(github === null ? {} : { github }),
    },
    // Deleting the account asks for a confirmation by email.
    user: {
      deleteUser: {
        enabled: true,
        // The link goes by email: magic-link users have no password to confirm with.
        sendDeleteAccountVerification: ({ user, url }) =>
          sendDeleteAccount({ email: user.email, url }),
        // 409 when the user is the only owner of an organization with other members; the
        // organizations they are alone in are deleted first (purge, grace period).
        beforeDelete: (user) => asApiError(() => prepareAccountDelete(user.id)),
      },
    },
    hooks: {
      before: createAuthMiddleware(async (ctx) => {
        // the sole-owner rule at the request, so the user learns it before an email is sent.
        if (ctx.path === "/delete-user") {
          const current = await getSessionFromCtx(ctx);
          if (current) {
            await asApiError(async () =>
              assertAccountDeletable(
                await accountOrganizations(current.user.id),
              ),
            );
          }
          return;
        }
        // An organization marked deleted answers no organization endpoint (its members lose
        // access at once).
        if (ctx.path.startsWith("/organization/")) {
          await assertOrganizationLive(db, ctx);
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
      // A deleted organization stays out of the user's list until the purge removes its rows.
      after: createAuthMiddleware(async (ctx) => {
        if (ctx.path !== "/organization/list") return;
        const returned = organizationListSchema.safeParse(ctx.context.returned);
        if (!returned.success || returned.data.length === 0) return;
        const deleted = await deletedOrganizationIds(
          db,
          returned.data.map((o) => o.id),
        );
        if (deleted.size === 0) return;
        return ctx.json(returned.data.filter((o) => !deleted.has(o.id)));
      }),
    },
    databaseHooks: {
      user: {
        create: {
          // A user is created only with a verified email, whatever the path: the magic link
          // creates verified users, and a social sign-up (redirect callback or ID token, any
          // provider) carries the provider's email_verified. An unverified one would make an
          // unverified user who could take invitations sent to that address. Returning false
          // aborts it; the callback sends the browser to `/login?error=unable_to_create_user`.
          before: (user) =>
            Promise.resolve(user.emailVerified ? undefined : false),
        },
      },
      session: {
        create: {
          // Start every session in the user's oldest organization, if any.
          before: async (session) => {
            const [first] = await db
              .select({ organizationId: schema.member.organizationId })
              .from(schema.member)
              .where(
                and(
                  eq(schema.member.userId, session.userId),
                  sql`not ctxflow_organization_deleted(${schema.member.organizationId})`,
                ),
              )
              .orderBy(asc(schema.member.createdAt))
              .limit(1);
            return {
              data: {
                ...session,
                activeOrganizationId: first?.organizationId ?? null,
              },
            };
          },
        },
      },
    },
    plugins: [
      magicLink({ sendMagicLink, storeToken: "hashed" }),
      organization({
        ac,
        roles,
        allowUserToCreateOrganization: true,
        // The only delete is `DELETE /api/organization`: it marks the organization (grace period,
        // purge) and cancels its invitations, which the plugin's endpoint would skip.
        disableOrganizationDeletion: true,
        // Only a verified email accepts an invitation sent to it.
        requireEmailVerificationOnInvitation: true,
        organizationLimit: 10,
        organizationHooks: {
          // `members.max`: an invitation holds a seat while pending; a member who joins by an
          // invitation takes the seat it already holds, and a direct add takes a new one.
          beforeCreateInvitation: async ({ invitation }) => {
            await assertMemberRoom(db, invitation.organizationId, {
              withPending: true,
            });
          },
          beforeAcceptInvitation: async ({ invitation }) => {
            await assertMemberRoom(db, invitation.organizationId, {
              withPending: false,
            });
          },
          beforeAddMember: async ({ member }) => {
            await assertMemberRoom(db, member.organizationId, {
              withPending: true,
            });
          },
          beforeCreateOrganization: ({ organization }) => {
            const name = checkOrganizationName(organization.name);
            return Promise.resolve(
              name === undefined
                ? undefined
                : { data: { ...organization, name } },
            );
          },
          beforeUpdateOrganization: ({ organization }) => {
            const name = checkOrganizationName(organization.name);
            return Promise.resolve(
              name === undefined ? undefined : { data: { name } },
            );
          },
        },
        sendInvitationEmail: ({ id, email, role, organization }) =>
          sendInvitation({
            id,
            email,
            role,
            organizationName: organization.name,
            url: `${(process.env.BETTER_AUTH_URL ?? "").replace(/\/$/, "")}/accept-invitation/${id}`,
          }),
      }),
    ],
  });
}

export type Auth = ReturnType<typeof createAuth>;
