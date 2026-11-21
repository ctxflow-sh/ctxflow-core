import { betterAuth } from "better-auth";
import { drizzleAdapter } from "better-auth/adapters/drizzle";
import { magicLink, organization } from "better-auth/plugins";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import { sendMagicLink } from "./send-magic-link";

/** True when Google OAuth credentials are configured in the environment. */
export function isGoogleEnabled(): boolean {
  return Boolean(
    process.env.GOOGLE_CLIENT_ID && process.env.GOOGLE_CLIENT_SECRET,
  );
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
    plugins: [magicLink({ sendMagicLink }), organization()],
  });
}

export type Auth = ReturnType<typeof createAuth>;
