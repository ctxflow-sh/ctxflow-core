import { apiKey } from "@better-auth/api-key";
import { betterAuth } from "better-auth";
import { APIError } from "better-auth/api";
import { magicLink, organization } from "better-auth/plugins";
import { z } from "zod";
import {
  PASSWORD_MAX_LENGTH,
  PASSWORD_MIN_LENGTH,
  type AuthProviders,
} from "#shared/instance";
import { ac, roles } from "#shared/access";
import {
  CREDENTIAL_PREFIXES,
  PERSONAL_TOKEN_MAX_DAYS,
  SERVICE_KEY_MAX_DAYS_LIMIT,
} from "#shared/credentials";
import { stripTrailingSlashes } from "#shared/oauth";
import { organizationNameSchema } from "#shared/tenancy";
import { oauthIdentity, parseOAuthEnv } from "../oauth/oauth.rules";
import {
  authDatabase,
  authDb,
  findOldestLiveOrganizationId,
  type AuthDb,
} from "../auth/auth.repo";
import {
  SIGNUP_CLOSED_CODE,
  parseAuthMethods,
  parseSignupMode,
  type AuthMethod,
} from "../auth/auth.rules";
import {
  assertMemberRoom,
  assertSetupAllowed,
  isPasswordSignupAllowed,
  isSignupAllowed,
} from "../auth/auth.service";
import { CLIENT_IP_HEADER } from "../auth/client-ip";
import { sendDeleteAccount } from "../auth/send-delete-account";
import { sendInvitation } from "../auth/send-invitation";
import { sendMagicLink } from "../auth/send-magic-link";
import { logLine } from "../log";
import { mailConfigured } from "../mail";
import { prepareAccountDelete } from "../purge/purge.service";
import { perRequest } from "../utils/request-scope";
import {
  afterHook,
  asApiError,
  beforeHook,
  revokeGrantsLogged,
} from "./auth-hooks";
import { oauthDisabledPaths, oauthPlugins } from "./auth-oauth";
import { isInstanceAdmin } from "./require-instance-admin";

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

/** The sign-in methods `CTXFLOW_AUTH_METHODS` enables. */
export function authMethods(
  env: NodeJS.ProcessEnv = process.env,
): AuthMethod[] {
  const value = env.CTXFLOW_AUTH_METHODS;
  // Mail only matters for the default, so an explicit list never reads the mail configuration.
  const defaulted = (value ?? "").trim() === "";
  return parseAuthMethods(value, defaulted && mailConfigured(env));
}

/** Which sign-in methods and providers are enabled in the environment, and whether mail is configured (`setupOpen` needs the database: the procedure adds it). */
export function enabledAuthProviders(): Omit<
  AuthProviders,
  "setupOpen" | "setupAdminConfigured"
> {
  const methods = authMethods();
  return {
    password: methods.includes("password"),
    magicLink: methods.includes("magic-link"),
    mail: mailConfigured(),
    google: oauthCredentials("google") !== null,
    github: oauthCredentials("github") !== null,
  };
}

/**
 * Paths of the api-key plugin that `/api/auth/*` does not serve. Keys are created, listed and
 * revoked only by our own procedures (`server/credentials`), which apply the role ceiling and the
 * expiry policy; the plugin's endpoints would skip both. `disabledPaths` closes the HTTP router
 * only: `auth.api.*` calls from the server still work. `verify` and `delete-all-expired-api-keys`
 * are server-only endpoints in the plugin and have no HTTP route, so they are not listed.
 */
const API_KEY_DISABLED_PATHS = [
  "/api-key/create",
  "/api-key/get",
  "/api-key/update",
  "/api-key/delete",
  "/api-key/list",
];

/**
 * Endpoints of the magic-link plugin, answered 404 unless `CTXFLOW_AUTH_METHODS` has `magic-link`.
 * The plugin stays registered and these paths are closed instead: leaving the plugin out of the
 * list would drop its session and user types from the instance type the rest of the server uses.
 */
const MAGIC_LINK_PATHS = ["/sign-in/magic-link", "/magic-link/verify"];

/**
 * Endpoints that the password method adds and that stay answered 404 whatever `CTXFLOW_AUTH_METHODS`
 * says: the account is created only by our own entry points (`server/orpc/procedures/auth.ts`),
 * and the reset and email-verification mails are not offered. `auth.api.signUpEmail` still works
 * from the server; the user-create hook decides every call (see `isPasswordSignupAllowed`).
 * `/reset-password/:token` has a parameter, so it is closed in the before hook (`beforeHook`).
 */
const PASSWORD_ALWAYS_CLOSED_PATHS = [
  "/sign-up/email",
  "/request-password-reset",
  "/reset-password",
  "/send-verification-email",
  "/verify-password",
];

/** Endpoints answered 404 unless `CTXFLOW_AUTH_METHODS` has `password`. `/set-password` has no HTTP route (server only). */
const PASSWORD_PATHS = ["/sign-in/email", "/change-password"];

/** Path of the Better Auth endpoint that creates an account with a password. */
const PASSWORD_SIGNUP_PATH = "/sign-up/email";

/** The invitation id that a password sign-up carries in its body (only our own `join` procedure sets it). */
const invitationBodySchema = z.object({ invitationId: z.string().min(1) });

/**
 * Whether a password sign-up of `email` is allowed: the first admin of an empty instance, or the
 * holder of a pending invitation id. Only the `join` entry point asks it first (to refuse before any
 * hashing and before the email is looked up); `setup` uses the setup refusal rule
 * (`assertFirstAdminSetup`). The user-create hook asks this decision again for both.
 */
export function passwordSignupAllowedFor(
  email: string,
  invitationId: string | undefined,
): Promise<boolean> {
  return isPasswordSignupAllowed({
    email,
    invitationId,
    passwordEnabled: authMethods().includes("password"),
    isInstanceAdmin,
  });
}

/** The first-admin setup of `email` goes on, or a `DomainError` says why not (see `assertSetupAllowed`). */
export function assertFirstAdminSetup(email: string): Promise<void> {
  return assertSetupAllowed({
    email,
    passwordEnabled: authMethods().includes("password"),
    isInstanceAdmin,
  });
}

/**
 * Options both api-key configurations share. The plugin's rate limit is off: its window restarts
 * on every accepted request, so a steady client would be refused while under the limit. Our own
 * counter does it (`consumeKeyRate`, `API_KEY_RATE_LIMIT`).
 */
const API_KEY_COMMON = {
  enableMetadata: true,
  maximumNameLength: 80,
  rateLimit: { enabled: false },
} as const;

/** The public URL of the app (`BETTER_AUTH_URL`); the dev server may run without it. */
export function publicBaseUrl(env: NodeJS.ProcessEnv = process.env): string {
  return stripTrailingSlashes(
    env.BETTER_AUTH_URL?.trim() || "http://localhost:3000",
  );
}

/** Origin of the Vite dev server (`vite.config.ts`): the SPA is opened there in `pnpm dev`, not at `BETTER_AUTH_URL`. */
const DEV_SPA_ORIGIN = "http://localhost:5173";

const MIN_SECRET_LENGTH = 32;

/** Fails fast when BETTER_AUTH_SECRET is missing, short or a placeholder, or when `CTXFLOW_AUTH_METHODS` is invalid. */
export function assertAuthEnv(): void {
  parseSignupMode(process.env.CTXFLOW_SIGNUP);
  authMethods();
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
 * The api-key plugin typed by what the server calls of it. The full type of the plugin (every
 * endpoint with its OpenAPI shape and the hook context) makes the type of the Better Auth
 * instance too large for the compiler to write in a declaration file (TS7056).
 */
type CredentialsPlugin = Pick<ReturnType<typeof apiKey>, "id" | "version"> & {
  endpoints: Pick<
    ReturnType<typeof apiKey>["endpoints"],
    "createApiKey" | "verifyApiKey"
  >;
};
const credentialsPlugin: (
  ...args: Parameters<typeof apiKey>
) => CredentialsPlugin = apiKey;

/**
 * Builds the Better Auth instance on top of a Drizzle client.
 * Secret and base URL come from BETTER_AUTH_SECRET / BETTER_AUTH_URL.
 */
function createAuth(db: AuthDb) {
  const oauth = parseOAuthEnv(process.env);
  const signupMode = parseSignupMode(process.env.CTXFLOW_SIGNUP);
  const methods = authMethods();
  const identity = oauthIdentity(publicBaseUrl());
  const google = oauthCredentials("google");
  const github = oauthCredentials("github");
  return betterAuth({
    // Dev only: the Vite origin. A built server (Node, Workers) trusts just the base URL.
    trustedOrigins: import.meta.dev ? [DEV_SPA_ORIGIN] : [],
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
    disabledPaths: [
      ...API_KEY_DISABLED_PATHS,
      ...PASSWORD_ALWAYS_CLOSED_PATHS,
      ...(methods.includes("password") ? [] : PASSWORD_PATHS),
      ...(methods.includes("magic-link") ? [] : MAGIC_LINK_PATHS),
      ...oauthDisabledPaths(oauth),
    ],
    // Non-API errors (a database error) are rethrown to the route, which maps the ones it knows.
    onAPIError: { throw: true },
    database: authDatabase(db),
    emailAndPassword: {
      enabled: methods.includes("password"),
      minPasswordLength: PASSWORD_MIN_LENGTH,
      maxPasswordLength: PASSWORD_MAX_LENGTH,
    },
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
        beforeDelete: (user) => asApiError(() => prepareAccountDelete(user.id)),
      },
    },
    hooks: { before: beforeHook(oauth, identity), after: afterHook() },
    databaseHooks: {
      user: {
        create: {
          // A user is created only with a verified email, whatever the path: the magic link
          // creates verified users, and a social sign-up (redirect callback or ID token, any
          // provider) carries the provider's email_verified. An unverified one would make an
          // unverified user who could take invitations sent to that address. Returning false
          // aborts it; the callback sends the browser to `/login?error=unable_to_create_user`.
          //
          // With sign-up closed (`CTXFLOW_SIGNUP`), a new account also needs an invitation to its
          // email, or to be an instance admin. This runs for every path that creates a user, so
          // the magic link and the social callbacks are covered the same way; the browser lands
          // on `/login?error=signup_closed`.
          //
          // A password sign-up proves nothing about the email, so it has its own rule: only the
          // first admin of an empty instance and an invitation holder, whatever `CTXFLOW_SIGNUP`
          // says, and then the account is created verified (the admin list is configuration, the
          // invitation link is what the invited person received).
          before: async (user, context) => {
            if (context?.path === PASSWORD_SIGNUP_PATH) {
              const invitation = invitationBodySchema.safeParse(context.body);
              const allowed = await passwordSignupAllowedFor(
                user.email,
                invitation.success ? invitation.data.invitationId : undefined,
              );
              if (!allowed) {
                throw new APIError("FORBIDDEN", {
                  message: "Sign-up is closed on this instance.",
                  code: SIGNUP_CLOSED_CODE,
                });
              }
              return { data: { emailVerified: true } };
            }
            if (!user.emailVerified) return false;
            const allowed = await isSignupAllowed(
              signupMode,
              user.email,
              isInstanceAdmin({ email: user.email, emailVerified: true }),
            );
            if (!allowed) {
              throw new APIError("FORBIDDEN", {
                message: "Sign-up is closed on this instance.",
                code: SIGNUP_CLOSED_CODE,
              });
            }
            return undefined;
          },
        },
      },
      session: {
        create: {
          // Start every session in the user's oldest organization, if any.
          before: async (session) => {
            const organizationId = await findOldestLiveOrganizationId(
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
      credentialsPlugin([
        {
          ...API_KEY_COMMON,
          // Service key: owned by an organization, for CI.
          configId: "service",
          references: "organization",
          defaultPrefix: CREDENTIAL_PREFIXES.service,
          startingCharactersConfig: {
            shouldStore: true,
            charactersLength: CREDENTIAL_PREFIXES.service.length + 4,
          },
          keyExpiration: {
            minExpiresIn: 1,
            maxExpiresIn: SERVICE_KEY_MAX_DAYS_LIMIT,
          },
        },
        {
          ...API_KEY_COMMON,
          // Personal access token: owned by a user, for scripts; always expires.
          configId: "personal",
          references: "user",
          // Off, and no getter: a personal token never becomes a session. `requireCredential`
          // (`server/http/require-credential.ts`) verifies it on the public procedures only.
          enableSessionForAPIKeys: false,
          // Belt and braces: were the session option switched on, the plugin would turn a key found
          // by this getter into the full session of its owner on any request. No header is read.
          customAPIKeyGetter: () => null,
          defaultPrefix: CREDENTIAL_PREFIXES.personal,
          startingCharactersConfig: {
            shouldStore: true,
            charactersLength: CREDENTIAL_PREFIXES.personal.length + 4,
          },
          keyExpiration: {
            minExpiresIn: 1,
            maxExpiresIn: PERSONAL_TOKEN_MAX_DAYS,
          },
        },
      ]),
      magicLink({
        // `disabledPaths` closes the HTTP router only; `auth.api.*` calls would still get here.
        sendMagicLink: (message) =>
          asApiError(() =>
            methods.includes("magic-link")
              ? sendMagicLink(message)
              : Promise.reject(
                  new APIError("NOT_FOUND", {
                    message: "Sign-in by email link is not enabled.",
                  }),
                ),
          ),
        storeToken: "hashed",
      }),
      organization({
        ac,
        roles,
        allowUserToCreateOrganization: true,
        // The only delete is `DELETE /api/v1/organization`: it marks the organization (grace period,
        // purge) and cancels its invitations, which the plugin's endpoint would skip.
        disableOrganizationDeletion: true,
        // Only a verified email accepts an invitation sent to it.
        requireEmailVerificationOnInvitation: true,
        organizationLimit: 10,
        organizationHooks: {
          // `members.max`: an invitation holds a seat while pending; a member who joins by an
          // invitation takes the seat it already holds, and a direct add takes a new one.
          beforeCreateInvitation: async ({ invitation }) => {
            await assertMemberRoom(invitation.organizationId, {
              withPending: true,
            });
          },
          beforeAcceptInvitation: async ({ invitation }) => {
            await assertMemberRoom(invitation.organizationId, {
              withPending: false,
            });
          },
          beforeAddMember: async ({ member }) => {
            await assertMemberRoom(member.organizationId, {
              withPending: true,
            });
          },
          // Joining starts from no OAuth grant: a revoke missed when the user left heals here.
          afterAddMember: ({ member }) =>
            revokeGrantsLogged(
              member.userId,
              member.organizationId,
              "/organization/add-member",
            ),
          afterAcceptInvitation: ({ member }) =>
            revokeGrantsLogged(
              member.userId,
              member.organizationId,
              "/organization/accept-invitation",
            ),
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
      ...oauthPlugins(oauth, identity),
    ],
  });
}

export type Auth = ReturnType<typeof createAuth>;

/** Better Auth instance: shared on Node, one per request on Workers (its adapter holds the DB client). */
export const useAuth: () => Auth = perRequest(() => createAuth(authDb()));
