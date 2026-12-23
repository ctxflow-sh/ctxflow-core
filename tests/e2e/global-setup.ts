import { randomBytes } from "node:crypto";
import type { FullConfig } from "@playwright/test";
import {
  createEmptyInstance,
  type EmptyInstance,
} from "./support/empty-instance.ts";
import { startBuiltServer } from "./support/server.ts";
import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { setupStack } from "./support/stack.ts";

/** Environment variables through which the workers learn about the stack started here. */
export const E2E_ENV = {
  adminUrl: "CTXFLOW_E2E_RUNTIME_ADMIN_URL",
  appUrl: "CTXFLOW_E2E_RUNTIME_APP_URL",
  baseUrl: "CTXFLOW_E2E_RUNTIME_BASE_URL",
  authSecret: "CTXFLOW_E2E_RUNTIME_AUTH_SECRET",
  licenseStubUrl: "CTXFLOW_E2E_RUNTIME_LICENSE_STUB_URL",
  licenseServerUrl: "CTXFLOW_E2E_RUNTIME_LICENSE_SERVER_URL",
  emptyAppUrl: "CTXFLOW_E2E_RUNTIME_EMPTY_APP_URL",
} as const;

/** Verified email that the e2e server lists in `CTXFLOW_INSTANCE_ADMINS`. */
export const E2E_INSTANCE_ADMIN_EMAIL = "e2e-instance-admin@example.test";

/** Terms and privacy settings of the e2e server; a spec that starts its own server reuses them, so its login page asks for the terms too. */
export const E2E_LEGAL_ENV = {
  CTXFLOW_LEGAL_TERMS_URL: "https://ctxflow.sh/terms",
  CTXFLOW_LEGAL_PRIVACY_URL: "https://ctxflow.sh/privacy",
  CTXFLOW_LEGAL_TERMS_VERSION: "2026-12-05",
} as const;

/**
 * Real Postgres (compose project `ctxflow-e2e-<pid>`, or the `CTXFLOW_E2E_*_URL` database in CI),
 * migrated, the Go server built, and started with a generated auth secret. Returns the
 * teardown: stops the server and removes the databases. It also makes a copy of the migrated database
 * with no user, before the server connects to the original (a copy needs an idle template), for the
 * specs that start their own server on a fresh instance.
 */
export default async function globalSetup(
  _config: FullConfig,
): Promise<() => Promise<void>> {
  const stack = setupStack("E2E");
  let stub: LicenseStub | undefined;
  let empty: EmptyInstance | undefined;
  try {
    empty = await createEmptyInstance(stack);
    process.env[E2E_ENV.emptyAppUrl] = empty.appUrl;
    stub = await startLicenseStub();
    const authSecret = randomBytes(32).toString("hex");
    const server = await startBuiltServer(stack.appUrl, authSecret, {
      CTXFLOW_TRUSTED_IP_HEADER: "x-ctxflow-e2e-client-ip",
      ...E2E_LEGAL_ENV,
      CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
      CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
        { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
      ]),
      CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
      CTXFLOW_LICENSE_CACHE_SECONDS: "0",
      // The judge-run spec serves its fake model on loopback.
      CTXFLOW_ALLOW_PRIVATE_MODEL_ENDPOINTS: "1",
    });
    process.env[E2E_ENV.adminUrl] = stack.adminUrl;
    process.env[E2E_ENV.appUrl] = stack.appUrl;
    process.env[E2E_ENV.baseUrl] = server.baseUrl;
    process.env[E2E_ENV.authSecret] = authSecret;
    process.env[E2E_ENV.licenseStubUrl] = stub.controlUrl;
    process.env[E2E_ENV.licenseServerUrl] = stub.baseUrl;
    const running = stub;
    const emptyInstance = empty;
    return async () => {
      server.process.kill("SIGTERM");
      running.process.kill("SIGTERM");
      await emptyInstance.drop();
      stack.down();
    };
  } catch (error) {
    stub?.process.kill("SIGTERM");
    await empty?.drop();
    stack.down();
    throw error;
  }
}
