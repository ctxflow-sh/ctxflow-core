import { spawn, type ChildProcess } from "node:child_process";
import { readFileSync } from "node:fs";
import { createServer } from "node:net";
import { gunzipSync } from "node:zlib";
import type postgres from "postgres";
import { inject } from "vitest";
import { AUTH_SECRET, seedTenant, type Tenant } from "./seed.ts";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once("error", reject);
    probe.listen(0, () => {
      const address = probe.address();
      const port = typeof address === "object" && address ? address.port : 0;
      probe.close(() => resolve(port));
    });
  });
}

/** The built Nuxt server running as a child process against the test database. */
export interface RunningServer {
  baseUrl: string;
  process: ChildProcess;
}

/** Starts the built server (`.output`) as the app role and waits until `/api/health` is ok. */
export async function startServer(): Promise<RunningServer> {
  const port = await freePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  // Allowlisted env: Vitest sets `TEST`, which Nitro reads as "test mode" and so never starts its
  // scheduled tasks (the normalize sweep); the server under test must run as in production.
  const inherited = Object.fromEntries(
    Object.entries(process.env).filter(([name]) =>
      /^(PATH|HOME|LANG|TZ|NODE_.*)$/.test(name),
    ),
  );
  const child = spawn("node", [".output/server/index.mjs"], {
    stdio: ["ignore", "ignore", "inherit"],
    env: {
      ...inherited,
      NODE_ENV: "production",
      PORT: String(port),
      HOST: "127.0.0.1",
      NUXT_DATABASE_URL: inject("appUrl"),
      BETTER_AUTH_SECRET: AUTH_SECRET,
      BETTER_AUTH_URL: baseUrl,
      CTXFLOW_MAIL_TRANSPORT: "log",
    },
  });
  for (let i = 0; i < 240; i++) {
    const ok = await fetch(`${baseUrl}/api/health`)
      .then(
        async (r) => ((await r.json()) as { status?: string }).status === "ok",
      )
      .catch(() => false);
    if (ok) return { baseUrl, process: child };
    await sleep(500);
  }
  child.kill("SIGTERM");
  throw new Error("the Nuxt server did not become healthy");
}

/** POSTs an OTLP/JSON body to `/v1/traces` with the key of `secret` (none when undefined). */
export function postTraces(
  server: RunningServer,
  secret: string | undefined,
  body: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}/v1/traces`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(secret === undefined ? {} : { authorization: `Bearer ${secret}` }),
    },
    body: JSON.stringify(body),
  });
}

/**
 * Waits, polling until `timeoutMs`, for the normalizer cursor of the environment to reach the head
 * of its ledger (the run is a background job of the server, not part of the response).
 */
export async function waitNormalized(
  admin: postgres.Sql,
  tenant: Tenant,
  timeoutMs = 90_000,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const [row] = await admin<{ head: string | null; cursor: string | null }[]>`
      select
        (select max(seq) from evidence_event where tenant_id = ${tenant.tenantId}
          and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId})::text as head,
        (select last_seq from normalize_cursor where tenant_id = ${tenant.tenantId}
          and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId})::text as cursor`;
    if (row?.head != null && row.head === row.cursor) return;
    if (Date.now() > deadline) {
      throw new Error(
        `normalizer did not reach the ledger head: head=${row?.head} cursor=${row?.cursor}`,
      );
    }
    await sleep(250);
  }
}

/** GETs a JSON API route as the signed-in user whose session `cookie` is given (see `seedSession`). */
export async function getJson<T>(
  server: RunningServer,
  cookie: string,
  path: string,
): Promise<T> {
  const res = await fetch(`${server.baseUrl}${path}`, {
    headers: { cookie },
  });
  if (!res.ok) throw new Error(`GET ${path} -> ${res.status}`);
  return (await res.json()) as T;
}

/** GETs a route as the signed-in user whose session `cookie` is given and returns the raw response. */
export function getRaw(
  server: RunningServer,
  cookie: string,
  path: string,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, { headers: { cookie } });
}

/** Seeds an environment, posts every request of a spike fixture and waits for the normalizer. */
export async function ingestFixture(
  admin: postgres.Sql,
  server: RunningServer,
  name: string,
): Promise<Tenant> {
  const tenant = await seedTenant(admin, name.replace("_", "-"));
  const file = new URL(
    `../fixtures/spike/${name}.otlp.json.gz`,
    import.meta.url,
  );
  const requests = JSON.parse(
    gunzipSync(readFileSync(file)).toString("utf8"),
  ) as unknown[];
  for (const body of requests) {
    const res = await postTraces(server, tenant.secret, body);
    if (res.status !== 200) {
      throw new Error(`POST /v1/traces -> ${res.status}`);
    }
  }
  await waitNormalized(admin, tenant);
  return tenant;
}
