import { randomBytes } from "node:crypto";
import type { FullConfig } from "@playwright/test";
import { startBuiltServer } from "../support/server.ts";
import { startLicenseStub, type LicenseStub } from "../support/license-stub.ts";
import { setupStack } from "../support/stack.ts";

/** Environment variables through which the workers learn about the stack started here. */
export const E2E_ENV = {
  adminUrl: "CTXFLOW_E2E_RUNTIME_ADMIN_URL",
  baseUrl: "CTXFLOW_E2E_RUNTIME_BASE_URL",
  authSecret: "CTXFLOW_E2E_RUNTIME_AUTH_SECRET",
  licenseStubUrl: "CTXFLOW_E2E_RUNTIME_LICENSE_STUB_URL",
} as const;

/** Verified email that the e2e server lists in `CTXFLOW_INSTANCE_ADMINS`. */
export const E2E_INSTANCE_ADMIN_EMAIL = "e2e-instance-admin@example.test";

/**
 * Real Postgres (compose project `ctxflow-e2e-<pid>`, or the `CTXFLOW_E2E_*_URL` database in CI),
 * migrated, the app built, the license-server stub, and the built server started with a generated
 * auth secret against that stub. Returns the teardown: stops the server and the stub and removes the
 * database.
 */
export default async function globalSetup(
  _config: FullConfig,
): Promise<() => void> {
  const stack = setupStack("E2E");
  let stub: LicenseStub | undefined;
  try {
    stub = await startLicenseStub();
    const authSecret = randomBytes(32).toString("hex");
    const server = await startBuiltServer(stack.appUrl, authSecret, {
      CTXFLOW_TRUSTED_IP_HEADER: "x-ctxflow-e2e-client-ip",
      CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
      CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
        { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
      ]),
      CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
      CTXFLOW_LICENSE_CACHE_SECONDS: "0",
    });
    process.env[E2E_ENV.adminUrl] = stack.adminUrl;
    process.env[E2E_ENV.baseUrl] = server.baseUrl;
    process.env[E2E_ENV.authSecret] = authSecret;
    process.env[E2E_ENV.licenseStubUrl] = stub.controlUrl;
    const running = stub;
    return () => {
      server.process.kill("SIGTERM");
      running.process.kill("SIGTERM");
      stack.down();
    };
  } catch (error) {
    stub?.process.kill("SIGTERM");
    stack.down();
    throw error;
  }
}
