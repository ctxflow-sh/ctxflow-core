import { betterAuth } from "better-auth";
import { APIError } from "better-auth/api";
import { magicLink, organization } from "better-auth/plugins";
import type { AuthProviders } from "#shared/instance";
import { ac, roles } from "#shared/access";
import { organizationNameSchema } from "#shared/tenancy";
import {
  authDatabase,
  authDb,
  findOldestLiveOrganizationId,
  type AuthDb,
} from "../auth/auth.repo";
import { assertMemberRoom } from "../auth/auth.service";
import { CLIENT_IP_HEADER } from "../auth/client-ip";
import { sendDeleteAccount } from "../auth/send-delete-account";
import { sendInvitation } from "../auth/send-invitation";
import { sendMagicLink } from "../auth/send-magic-link";
import { logLine } from "../log";
import { prepareAccountDelete } from "../purge/account";
import { perRequest } from "../utils/request-scope";
import { afterHook, asApiError, beforeHook } from "./auth-hooks";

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

/**
 * Builds the Better Auth instance on top of a Drizzle client.
 * Secret and base URL come from BETTER_AUTH_SECRET / BETTER_AUTH_URL.
 */
function createAuth(db: AuthDb) {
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
    database: authDatabase(db),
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
          asApiError(() => sendDeleteAccount({ email: user.email, url })),
        // 409 when the user is the only owner of an organization with other members; the
        // organizations they are alone in are deleted first (purge, grace period).
        beforeDelete: (user) =>
          asApiError(() => prepareAccountDelete(db, user.id)),
      },
    },
    hooks: { before: beforeHook(db), after: afterHook(db) },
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
            const organizationId = await findOldestLiveOrganizationId(
              db,
              session.userId,
            );
            return {
              data: {
                ...session,
                activeOrganizationId: organizationId ?? null,
              },
            };
          },
        },
      },
    },
    plugins: [
      magicLink({
        sendMagicLink: (message) => asApiError(() => sendMagicLink(message)),
        storeToken: "hashed",
      }),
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
          asApiError(() =>
            sendInvitation({
              id,
              email,
              role,
              organizationName: organization.name,
              url: `${(process.env.BETTER_AUTH_URL ?? "").replace(/\/$/, "")}/accept-invitation/${id}`,
            }),
          ),
      }),
    ],
  });
}

export type Auth = ReturnType<typeof createAuth>;

/** Better Auth instance: shared on Node, one per request on Workers (its adapter holds the DB client). */
export const useAuth: () => Auth = perRequest(() => createAuth(authDb()));
