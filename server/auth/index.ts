import { betterAuth } from "better-auth";
import { drizzleAdapter } from "better-auth/adapters/drizzle";
import { magicLink, organization } from "better-auth/plugins";
import { asc, eq } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import { ac, roles } from "../../shared/access";
import { sendInvitation } from "./send-invitation";
import { sendMagicLink } from "./send-magic-link";

/** True when Google OAuth credentials are configured in the environment. */
export function isGoogleEnabled(): boolean {
  return Boolean(
    process.env.GOOGLE_CLIENT_ID && process.env.GOOGLE_CLIENT_SECRET,
  );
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

/**
 * Builds the Better Auth instance on top of a Drizzle client.
 * Secret and base URL come from BETTER_AUTH_SECRET / BETTER_AUTH_URL.
 */
export function createAuth(db: PostgresJsDatabase<typeof schema>) {
  const googleId = process.env.GOOGLE_CLIENT_ID;
  const googleSecret = process.env.GOOGLE_CLIENT_SECRET;
  return betterAuth({
    database: drizzleAdapter(db, { provider: "pg", schema }),
    socialProviders:
      googleId && googleSecret
        ? { google: { clientId: googleId, clientSecret: googleSecret } }
        : {},
    databaseHooks: {
      session: {
        create: {
          // Start every session in the user's oldest organization, if any.
          before: async (session) => {
            const [first] = await db
              .select({ organizationId: schema.member.organizationId })
              .from(schema.member)
              .where(eq(schema.member.userId, session.userId))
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
        organizationLimit: 10,
        sendInvitationEmail: ({ id, email, role, organization }) =>
          sendInvitation({
            id,
            email,
            role,
            organizationName: organization.name,
            url: `${process.env.BETTER_AUTH_URL ?? ""}/accept-invitation/${id}`,
          }),
      }),
    ],
  });
}

export type Auth = ReturnType<typeof createAuth>;
