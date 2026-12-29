import { randomBytes } from "node:crypto";
import { test as base, expect, type BrowserContext } from "@playwright/test";
import postgres from "postgres";
import type { OrgRole } from "../../shared/access";
import { ingestFixture, type IngestOptions } from "./support/harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./support/seed.ts";
import { E2E_ENV } from "./global-setup.ts";

function requiredEnv(name: string): string {
  const value = process.env[name];
  if (value === undefined) throw new Error(`${name} is not set`);
  return value;
}

/** Seeding helpers over the real stack: SQL as the superuser, ingest through `POST /v1/traces`. */
export interface Seeder {
  /** Org, project, environment and API key with no signals. */
  emptyTenant(label: string): Promise<Tenant>;
  /** A second, empty environment in the project of `tenant`. */
  emptyEnvironment(tenant: Tenant, label: string): Promise<Tenant>;
  /** Org with the recorded-agent fixture `name` (e.g. `ctxobs`) ingested. */
  ingestedTenant(name: string, options?: IngestOptions): Promise<Tenant>;
  /** Signs in an owner (or a member with `role`) of `tenant` in `context` (a fresh user, or the verified user of `email`): a signed session cookie, no mailbox. */
  signIn(
    context: BrowserContext,
    tenant: Tenant,
    email?: string,
    role?: OrgRole,
  ): Promise<void>;
}

interface Fixtures {
  seed: Seeder;
}
interface WorkerFixtures {
  admin: postgres.Sql;
}

export const test = base.extend<Fixtures, WorkerFixtures>({
  admin: [
    // eslint-disable-next-line no-empty-pattern -- Playwright requires a destructured first argument.
    async ({}, use) => {
      const admin = postgres(requiredEnv(E2E_ENV.adminUrl));
      await use(admin);
      await admin.end();
    },
    { scope: "worker" },
  ],
  baseURL: async (
    // eslint-disable-next-line no-empty-pattern -- Playwright requires a destructured first argument.
    {},
    use,
  ) => {
    await use(requiredEnv(E2E_ENV.baseUrl));
  },
  contextOptions: async ({ contextOptions }, use) => {
    // Each browser keeps one address for its entire journey, like a real client.
    const address = `fd00:${randomBytes(14).toString("hex").match(/.{4}/g)!.join(":")}`;
    await use({
      ...contextOptions,
      extraHTTPHeaders: {
        ...contextOptions.extraHTTPHeaders,
        "x-ctxflow-e2e-client-ip": address,
      },
    });
  },
  seed: async ({ admin, baseURL }, use) => {
    const server = { baseUrl: baseURL ?? requiredEnv(E2E_ENV.baseUrl) };
    await use({
      emptyTenant: (label) => seedTenant(admin, label),
      emptyEnvironment: (tenant, label) =>
        seedEnvironment(admin, tenant, label),
      ingestedTenant: (name, options) =>
        ingestFixture(admin, server, name, options),
      signIn: async (context, tenant, email, role = "owner") => {
        const cookie = await seedSession(
          admin,
          tenant,
          requiredEnv(E2E_ENV.authSecret),
          role,
          email,
        );
        const [name = "", value = ""] = cookie.split(/=(.*)/s);
        await context.addCookies([{ name, value, url: server.baseUrl }]);
      },
    });
  },
});

/**
 * The `from`/`to` query of a window read (Tools, ...) that holds every span of `tenant`. Windows
 * are on the time a span was received, not on the time the fixture says it happened.
 */
export async function receivedWindowQuery(
  admin: postgres.Sql,
  tenant: Tenant,
): Promise<string> {
  const [row] = await admin<{ from: string; to: string }[]>`
    select to_char(min(received_at) - interval '1 hour', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') as "from",
           to_char(max(received_at) + interval '1 hour', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') as "to"
    from span where environment_id = ${tenant.environmentId}`;
  if (row === undefined) throw new Error("no spans received");
  return `from=${row.from}&to=${row.to}`;
}

export { expect };
