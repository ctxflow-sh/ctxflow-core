import { randomBytes } from "node:crypto";
import type { FullConfig } from "@playwright/test";
import { startBuiltServer } from "../support/server.ts";
import { setupStack } from "../support/stack.ts";

/** Environment variables through which the workers learn about the stack started here. */
export const E2E_ENV = {
  adminUrl: "CTXFLOW_E2E_RUNTIME_ADMIN_URL",
  baseUrl: "CTXFLOW_E2E_RUNTIME_BASE_URL",
  authSecret: "CTXFLOW_E2E_RUNTIME_AUTH_SECRET",
} as const;

/**
 * Real Postgres (compose project `ctxflow-e2e-<pid>`, or the `CTXFLOW_E2E_*_URL` database in CI),
 * migrated, the app built, and the built server started with a generated auth secret. Returns the
 * teardown: stops the server and removes the database.
 */
export default async function globalSetup(
  _config: FullConfig,
): Promise<() => void> {
  const stack = setupStack("E2E");
  try {
    const authSecret = randomBytes(32).toString("hex");
    const server = await startBuiltServer(stack.appUrl, authSecret, {
      CTXFLOW_TRUSTED_IP_HEADER: "x-ctxflow-e2e-client-ip",
      NUXT_PUBLIC_LEGAL_TERMS_URL: "https://ctxflow.sh/terms",
      NUXT_PUBLIC_LEGAL_PRIVACY_URL: "https://ctxflow.sh/privacy",
      NUXT_PUBLIC_LEGAL_TERMS_VERSION: "2026-12-05",
    });
    process.env[E2E_ENV.adminUrl] = stack.adminUrl;
    process.env[E2E_ENV.baseUrl] = server.baseUrl;
    process.env[E2E_ENV.authSecret] = authSecret;
    return () => {
      server.process.kill("SIGTERM");
      stack.down();
    };
  } catch (error) {
    stack.down();
    throw error;
  }
}
